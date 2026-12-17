package server

import (
	"context"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/flemzord/hive/internal/engine"
)

// SQLite owns the queue. A buffered signal only invalidates the worker's timer.
type GitHubQueue struct {
	server *Server
	policy engine.GitHubPolicy
	wake   chan struct{}
}

func (s *Server) NewGitHubQueue(policy engine.GitHubPolicy) *GitHubQueue {
	return &GitHubQueue{server: s, policy: policy, wake: make(chan struct{}, 1)}
}

func (q *GitHubQueue) Enqueue(ctx context.Context, delivery, digest string, req api.Request) (bool, error) {
	accepted, err := q.server.db.QueueGitHub(ctx, delivery, digest, req, q.policy)
	if err != nil {
		q.server.log.ErrorContext(ctx, "GitHub enqueue failed", "delivery", delivery, "result", fault(err).Code)
	} else if accepted && req.Labels["state"] == "merged" {
		q.server.notify()
	} else if accepted {
		select {
		case q.wake <- struct{}{}:
		default:
		}
	}
	return accepted, err
}

func (q *GitHubQueue) Run(ctx context.Context) {
	for ctx.Err() == nil {
		posted, next, err := q.server.db.FlushGitHub(ctx, q.policy)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			q.server.log.ErrorContext(ctx, "GitHub publication failed", "error", err)
			next = time.Now().Add(5 * time.Second)
		} else if posted {
			q.server.notify()
		}
		var timer <-chan time.Time
		if !next.IsZero() {
			timer = time.After(time.Until(next))
		}
		select {
		case <-ctx.Done():
			return
		case <-q.wake:
		case <-timer:
		}
	}
}
