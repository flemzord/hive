package engine

import (
	"context"
	"strings"
	"time"

	"github.com/flemzord/hive/internal/api"
)

const githubID = "i:github"
const githubDeliveryRetention = 7 * 24 * time.Hour

// GitHubDestination pins a configured channel before opening the receiver.
// Register the integration here so directory changes never reveal private deliveries.
func (e *Engine) GitHubDestination(ctx context.Context, ref string) (string, error) {
	if err := e.mu.enter(ctx); err != nil {
		return "", err
	}
	defer e.mu.Unlock()
	var id string
	err := e.transaction(ctx, func(c *command) error {
		ch, err := c.conversation(ref)
		if err != nil {
			return err
		}
		if ch.v.Archived {
			return invalid("channel is archived")
		}
		id = ch.v.ID
		return c.exec(`INSERT INTO participants(id,login,name,handle,last_seen,status)
 VALUES(?,'','GitHub','github:integration',0,'offline') ON CONFLICT(id) DO NOTHING`, githubID)
	})
	return id, err
}

// PublishGitHub is called only by the authenticated webhook receiver. The
// operator chooses the destination, never the webhook payload. A false result
// without an error means the delivery was already committed.
func (e *Engine) PublishGitHub(ctx context.Context, delivery, digest string, req api.Request) (bool, error) {
	return e.acceptGitHub(ctx, delivery, digest, req, nil)
}

func (e *Engine) acceptGitHub(ctx context.Context, delivery, digest string, req api.Request, policy *GitHubPolicy) (bool, error) {
	if !strings.HasPrefix(req.Channel, "c:") || !validLabel(delivery, 128) || len(digest) != 64 || req.Labels["source"] != "github" || req.ReplyTo != "" {
		return false, invalid("invalid GitHub delivery")
	}
	if err := e.mu.enter(ctx); err != nil {
		return false, err
	}
	defer e.mu.Unlock()
	var accepted bool
	err := e.transaction(ctx, func(c *command) error {
		if err := c.maintainIfDue(); err != nil {
			return err
		}
		// GitHub signs the body, but not the delivery ID. Deduplicate both
		// in the same transaction as the message or pending review.
		result, err := c.tx.ExecContext(ctx, `INSERT INTO github_deliveries(delivery,digest,created)
 VALUES(?,?,?) ON CONFLICT DO NOTHING`, delivery, digest, c.now.UnixMilli())
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		c.schedule(c.now.Add(githubDeliveryRetention))
		if policy != nil {
			accepted, err = c.queueGitHub(req, *policy)
			return err
		}
		accepted, err = c.sendGitHub(req)
		return err
	})
	return accepted && err == nil, err
}

func (c *command) sendGitHub(req api.Request) (bool, error) {
	ch, err := c.conversation(req.Channel)
	if err != nil {
		return false, err
	}
	c.actor = person{id: githubID}
	_, err = c.send(ch, api.Request{Op: "send", Text: req.Text, Metadata: req.Metadata, Labels: req.Labels})
	return err == nil, err
}
