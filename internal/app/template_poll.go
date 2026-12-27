package app

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/queue"
)

// BranchHeads says which commit each branch of a repository names now.
type BranchHeads interface {
	BranchHeads(ctx context.Context, owner, repo string, branches []string) (map[string]string, error)
}

// templatePollActor requests the syncs the template poll queues. No person
// asked for them, and requested_by is stored, not shown.
const templatePollActor domain.UserID = "system:template-poll"

// syncStagger is how far apart the syncs one poll queues start. Each clones its
// repository, and one push can move every template of a monorepo, so starting
// them together would hit GitHub, and the api's own disk and network, with all
// the clones at once.
const syncStagger = 2 * time.Second

// SyncMovedTemplates queues a sync of every template whose branch names a
// commit it is due to sync (domain.Template.SyncDue), asking heads once per
// repository, one repository at a time, and starting the syncs syncStagger
// apart. Nothing is planned or applied: a stack moves to the new
// revision only when someone changes it.
//
// A repository heads can't answer and a sync that can't be queued are logged
// and skipped, since the next poll tries again; only a list that can't be read,
// or ctx ending, fails the poll. A branch the repository lacks is skipped without a word: a
// template on a tag lands there every poll.
func (service *Service) SyncMovedTemplates(ctx context.Context, heads BranchHeads) error {
	templates, err := service.Templates.ListAllTemplates(ctx)
	if err != nil {
		return fmt.Errorf("list templates to poll: %w", err)
	}
	var delay time.Duration
	// The list holds one repository's templates together.
	for start := 0; start < len(templates); {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("poll templates: %w", err)
		}
		owner, repo := templates[start].RepoOwner, templates[start].RepoName
		end := start + 1
		for end < len(templates) && templates[end].RepoOwner == owner && templates[end].RepoName == repo {
			end++
		}
		delay = service.syncMovedRepository(ctx, heads, templates[start:end], delay)
		start = end
	}
	return nil
}

// syncMovedRepository asks heads once where the branches of one repository's
// templates point, and queues the syncs that are due, the first to start after
// delay. It returns the delay for the next repository's first.
func (service *Service) syncMovedRepository(ctx context.Context, heads BranchHeads, templates []domain.Template, delay time.Duration) time.Duration {
	owner, repo := templates[0].RepoOwner, templates[0].RepoName
	branches := make([]string, 0, len(templates))
	for _, template := range templates {
		branches = append(branches, template.SourceRef)
	}
	slices.Sort(branches)
	answer, err := heads.BranchHeads(ctx, owner, repo, slices.Compact(branches))
	if err != nil {
		slog.WarnContext(ctx, "template poll could not ask a repository where its branches point", "repository", owner+"/"+repo, "error", err)
		return delay
	}
	for _, template := range templates {
		head, ok := answer[template.SourceRef]
		if !ok || !template.SyncDue(head, service.Clock.Now()) {
			continue
		}
		// Read again: GitHub took a while to answer, and someone may have
		// pressed Sync or changed the ref meanwhile.
		fresh, err := service.Templates.GetTemplate(ctx, template.TenantID, template.ID)
		if err != nil || fresh.SourceRef != template.SourceRef || !fresh.SyncDue(head, service.Clock.Now()) {
			continue
		}
		if err := service.Work.InTx(ctx, func(ctx context.Context, tx TxRepo, enqueuer queue.Enqueuer) error {
			_, err := service.queueTemplateSync(ctx, tx, enqueuer, fresh, fresh.SourceRef, templatePollActor, head, delay)
			return err
		}); err != nil {
			slog.WarnContext(ctx, "template poll could not queue a sync", "template_id", template.ID, "commit", head, "error", err)
			continue
		}
		delay += syncStagger
	}
	return delay
}
