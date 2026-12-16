package githubhook

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/flemzord/hive/internal/api"
)

type user struct {
	Login string `json:"login"`
}
type team struct {
	Slug string `json:"slug"`
}
type repo struct {
	FullName string `json:"full_name"`
}
type branch struct {
	Ref  string `json:"ref"`
	SHA  string `json:"sha"`
	Repo repo   `json:"repo"`
}

// Only extract the fields needed for routing and review. In particular, do
// not persist the webhook's PR body, user profiles or installation details.
type pullRequestEvent struct {
	Action            string `json:"action"`
	Number            int64  `json:"number"`
	Repository        repo   `json:"repository"`
	RequestedReviewer user   `json:"requested_reviewer"`
	RequestedTeam     team   `json:"requested_team"`
	PullRequest       struct {
		UpdatedAt          string `json:"updated_at"`
		Title              string `json:"title"`
		User               user   `json:"user"`
		Head               branch `json:"head"`
		Base               branch `json:"base"`
		Merged             bool   `json:"merged"`
		Draft              bool   `json:"draft"`
		RequestedReviewers []user `json:"requested_reviewers"`
		RequestedTeams     []team `json:"requested_teams"`
	} `json:"pull_request"`
}

var commit = regexp.MustCompile(`^[a-fA-F0-9]{40}([a-fA-F0-9]{24})?$`)

func (p pullRequestEvent) message(channel, delivery string, debounce bool) (api.Request, error) {
	pr := p.PullRequest
	if p.Number <= 0 || !commit.MatchString(pr.Head.SHA) || strings.TrimSpace(pr.Title) == "" || pr.User.Login == "" {
		return api.Request{}, errors.New("incomplete pull request")
	}
	name := p.Repository.FullName
	org, repository, _ := strings.Cut(strings.ToLower(name), "/")
	number := strconv.FormatInt(p.Number, 10)
	labels := map[string]string{
		"source": "github", "type": "pull_request", "action": p.Action, "state": "open",
		"org": org, "repo": repository, "number": number, "author": strings.ToLower(pr.User.Login),
	}
	if p.Action == "closed" {
		labels["state"] = "closed"
		if pr.Merged {
			labels["state"] = "merged"
		}
	}
	if p.Action == "review_requested" {
		if p.RequestedReviewer.Login != "" {
			labels["reviewer"] = strings.ToLower(p.RequestedReviewer.Login)
		}
		if p.RequestedTeam.Slug != "" {
			labels["team"] = strings.ToLower(p.RequestedTeam.Slug)
		}
	}
	reviewers := make([]string, 0, len(pr.RequestedReviewers))
	for _, v := range pr.RequestedReviewers {
		reviewers = append(reviewers, v.Login)
	}
	teams := make([]string, 0, len(pr.RequestedTeams))
	for _, v := range pr.RequestedTeams {
		teams = append(teams, v.Slug)
	}
	if debounce && p.Action == "review_requested" {
		if login := p.RequestedReviewer.Login; login != "" && !slices.Contains(reviewers, login) {
			reviewers = append(reviewers, login)
		}
		if slug := p.RequestedTeam.Slug; slug != "" && !slices.Contains(teams, slug) {
			teams = append(teams, slug)
		}
	}
	// Build the sole link from the validated base repository and PR number.
	url := "https://github.com/" + name + "/pull/" + number
	fields := map[string]any{
		"delivery_id": delivery, "url": url, "title": pr.Title,
		"head_sha": pr.Head.SHA, "head_ref": pr.Head.Ref, "head_repo": pr.Head.Repo.FullName,
		"base_ref": pr.Base.Ref, "requested_reviewers": reviewers, "requested_teams": teams,
	}
	if debounce {
		fields["actions"] = []string{p.Action}
		if pr.UpdatedAt != "" {
			if _, err := time.Parse(time.RFC3339, pr.UpdatedAt); err != nil {
				return api.Request{}, errors.New("invalid pull request timestamp")
			}
			fields["updated_at"] = pr.UpdatedAt
		}
	}
	metadata, err := json.Marshal(fields)
	if err != nil || len(metadata) > 65536 {
		return api.Request{}, errors.New("invalid pull request metadata")
	}
	action := strings.ReplaceAll(p.Action, "_", " ")
	if p.Action == "synchronize" {
		action = "updated"
	} else if labels["state"] == "merged" {
		action = "merged"
	}
	text := fmt.Sprintf("[%s#%s](%s) · %s · Author %s\n%s", name, number, url, action, plain(pr.User.Login), plain(pr.Title))
	return api.Request{Op: "send", Channel: channel, Labels: labels, Text: text, Metadata: metadata}, nil
}

// Escape untrusted Markdown punctuation as character references. This also
// prevents automatic links and keeps title text on one line.
func plain(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r):
			b.WriteByte(' ')
		case r < 128 && !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != ' ':
			fmt.Fprintf(&b, "&#%d;", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
