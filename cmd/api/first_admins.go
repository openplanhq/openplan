package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/vishu42/openplan/internal/app"
)

// firstAdmins makes ids admins where nobody is one, and logs who, or that
// nobody is an admin yet. Its lines carry the ids in the message itself, for
// whoever reads the log to find out why they have no access.
func firstAdmins(ctx context.Context, admins app.PlatformAdmins, ids []string) error {
	first, err := admins.MakeFirst(ctx, ids)
	if err != nil {
		return fmt.Errorf("make the first admins: %w", err)
	}
	for _, id := range first.Made {
		slog.InfoContext(ctx, fmt.Sprintf("Made %s an admin: nobody was one yet, and OPENPLAN_FIRST_ADMIN_IDS names them.", id))
	}
	for _, id := range first.Ignored {
		slog.InfoContext(ctx, fmt.Sprintf(`OPENPLAN_FIRST_ADMIN_IDS names %[1]s, who isn't an admin. The setting is ignored because openplan already has an admin. To make them an admin, use the Access page, or run "openplan-api make-admin %[1]s" inside the api container.`, id))
	}
	if first.Admins == 0 {
		slog.WarnContext(ctx, `Nobody is an admin yet. Sign in to openplan, open "I run the server openplan is on" on the page you get, and paste the line it shows into a terminal.`)
	}
	return nil
}
