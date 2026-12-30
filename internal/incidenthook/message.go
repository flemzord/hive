package incidenthook

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/flemzord/hive/internal/api"
)

type named struct {
	Name string `json:"name"`
}
type status struct {
	Name     string `json:"name"`
	Category string `json:"category"`
}

func (s status) resolved() bool { return s.Category == "learning" || s.Category == "closed" }

type incident struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Visibility string   `json:"visibility"`
	Reference  string   `json:"reference"`
	Permalink  string   `json:"permalink"`
	Severity   named    `json:"severity"`
	Status     status   `json:"incident_status"`
	Teams      []string `json:"team_ids"`
	Fields     []struct {
		Field  named `json:"custom_field"`
		Values []struct {
			Entry  named `json:"value_catalog_entry"`
			Option struct {
				Value string `json:"value"`
			} `json:"value_option"`
			Text string `json:"value_text"`
		} `json:"values"`
	} `json:"custom_field_entries"`
}
type attributeValue struct {
	Entry   named  `json:"catalog_entry"`
	Literal string `json:"literal"`
	Label   string `json:"label"`
}
type alert struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Source     string `json:"alert_source_id"`
	Attributes []struct {
		Attribute named            `json:"attribute"`
		Value     attributeValue   `json:"value"`
		Array     []attributeValue `json:"array_value"`
	} `json:"attributes"`
}

func clean(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }), " ")
}

// Labels are scalar. Use the first available value for each supported dimension.
func dimension(labels map[string]string, name, value string) {
	key := strings.TrimSuffix(strings.ToLower(clean(name)), "s")
	if key != "team" && key != "service" {
		return
	}
	if v := strings.ToLower(clean(value)); labels[key] == "" && len(v) > 0 && len(v) <= 256 {
		labels[key] = v
	}
}

var malformed = errors.New("invalid incident.io payload")

func message(body []byte, delivery string) (api.Request, error) {
	var empty api.Request
	var envelope map[string]json.RawMessage
	var event string
	if json.Unmarshal(body, &envelope) != nil || json.Unmarshal(envelope["event_type"], &event) != nil || event == "" {
		return empty, malformed
	}
	data := envelope[event]
	labels := map[string]string{"source": "incidentio"}
	meta := map[string]string{"event_type": event, "delivery": delivery}
	var id, title, ref string
	switch event {
	case "public_alert.alert_created_v1", "public_alert.alert_resolved_v1":
		var a alert
		if json.Unmarshal(data, &a) != nil {
			return empty, malformed
		}
		id, title = a.ID, a.Title
		labels["type"] = "alert"
		labels["action"] = "firing"
		if event == "public_alert.alert_resolved_v1" {
			labels["action"] = "resolved"
		}
		labels["status"] = labels["action"]
		meta["alert_source_id"] = a.Source
		for _, attr := range a.Attributes {
			for _, v := range append(attr.Array, attr.Value) {
				dimension(labels, attr.Attribute.Name, cmp.Or(v.Entry.Name, v.Literal, v.Label))
			}
		}
	case "public_incident.incident_created_v2", "public_incident.incident_updated_v2", "public_incident.incident_status_updated_v2":
		var in incident
		if event == "public_incident.incident_status_updated_v2" {
			var change struct {
				Incident incident `json:"incident"`
				Previous status   `json:"previous_status"`
				New      status   `json:"new_status"`
			}
			if json.Unmarshal(data, &change) != nil {
				return empty, malformed
			}
			in = change.Incident
			if change.New.Category != "" {
				in.Status = change.New
			}
			labels["action"] = "status_changed"
			if in.Status.resolved() && !change.Previous.resolved() {
				labels["action"] = "resolved"
			}
		} else {
			if json.Unmarshal(data, &in) != nil {
				return empty, malformed
			}
			labels["action"] = "updated"
			if event == "public_incident.incident_created_v2" {
				labels["action"] = "created"
			}
		}
		if in.Visibility != "public" {
			return empty, nil
		}
		id, title, ref = in.ID, in.Name, clean(in.Reference)
		labels["type"] = "incident"
		labels["status"] = strings.ToLower(clean(cmp.Or(in.Status.Name, in.Status.Category)))
		if severity := strings.ToLower(clean(in.Severity.Name)); severity != "" {
			labels["severity"] = severity
		}
		meta["reference"], meta["permalink"], meta["status_category"] = ref, in.Permalink, in.Status.Category
		for _, field := range in.Fields {
			for _, v := range field.Values {
				dimension(labels, field.Field.Name, cmp.Or(v.Entry.Name, v.Option.Value, v.Text))
			}
		}
		if len(in.Teams) > 0 {
			dimension(labels, "team", in.Teams[0])
		}
	default:
		return empty, nil
	}
	title = clean(title)
	if clean(id) == "" || title == "" || len(title) > 8192 || len(ref) > 256 {
		return empty, malformed
	}
	labels["id"] = id
	for _, value := range labels {
		if value == "" || len(value) > 256 || clean(value) != value {
			return empty, malformed
		}
	}
	meta["id"] = id
	metadata, err := json.Marshal(meta)
	if err != nil || len(metadata) > 65536 {
		return empty, malformed
	}
	text := fmt.Sprintf("%s %s · %s", cmp.Or(ref, id), labels["action"], title)
	return api.Request{Text: text, Labels: labels, Metadata: metadata}, nil
}
