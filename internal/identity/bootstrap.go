package identity

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/formancehq/slack-agent/internal/publish"
)

// BootstrapSpace designates an existing OIDC subject as the first administrator
// of one new space. The zero value leaves provisioning disabled.
type BootstrapSpace struct {
	Subject   string `toml:"subject"`
	SpaceID   string `toml:"space_id"`
	SpaceName string `toml:"space_name"`
}

func (b BootstrapSpace) Validate() error {
	if b == (BootstrapSpace{}) {
		return nil
	}
	if strings.TrimSpace(b.Subject) == "" || len(b.Subject) > 255 ||
		!publish.ValidID(b.SpaceID) || strings.TrimSpace(b.SpaceName) == "" ||
		publish.Check(b.SpaceID, b.SpaceName) != nil {
		return errors.New("configuration d’amorçage de l’espace invalide")
	}
	return nil
}

func (b BootstrapSpace) provision(ctx context.Context, tx *sql.Tx, now time.Time, personID, subject string) error {
	if b.Subject == "" || b.Subject != subject {
		return nil
	}
	created, err := tx.ExecContext(ctx, `INSERT INTO spaces(space_id, name) VALUES(?1, ?2)
		ON CONFLICT(space_id) DO NOTHING`, b.SpaceID, b.SpaceName)
	if err != nil {
		return err
	}
	count, err := created.RowsAffected()
	if err != nil || count == 0 {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO memberships(space_id, person_id, can_read, can_write, can_manage_access)
		VALUES(?1, ?2, 1, 1, 1)`, b.SpaceID, personID); err != nil {
		return err
	}
	return audit(ctx, tx, now, personID, "", b.SpaceID, "space_bootstrap")
}
