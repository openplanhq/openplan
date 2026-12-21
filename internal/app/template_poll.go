package app

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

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

// SyncMovedTemplates queues a sync of every template whose branch names a
// commit it is due to sync (domain.Template.SyncDue), asking heads once per
// repository. Nothing is planned or applied: a stack moves to the new
// revision only when someone changes it.
//
// A repository heads can't answer and a sync that can't be queued are logged
// and skipped, since the next poll tries again; only a list that can't be read
// fails the poll. A branch the repository lacks is skipped without a word: a
// template on a tag lands there every poll.
func (service *Service) SyncMovedTemplates(ctx context.Context, heads BranchHeads) error {
	templates, err := service.Templates.ListAllTemplates(ctx)
	if err != nil {
		return fmt.Errorf("list templates to poll: %w", err)
	}
	// The list holds one repository's templates together.
	for start := 0; start < len(templates); {
		owner, repo := templates[start].RepoOwner, templates[start].RepoName
		end := start + 1
		for end < len(templates) && templates[end].RepoOwner == owner && templates[end].RepoName == repo {
			end++
		}
		service.syncMovedRepository(ctx, heads, templates[start:end])
		start = end
	}
	return nil
}

// syncMovedRepository asks heads once where the branches of one repository's
// templates point, and queues the syncs that are due.
func (service *Service) syncMovedRepository(ctx context.Context, heads BranchHeads, templates []domain.Template) {
	owner, repo := templates[0].RepoOwner, templates[0].RepoName
	branches := make([]string, 0, len(templates))
	for _, template := range templates {
		branches = append(branches, template.SourceRef)
	}
	slices.Sort(branches)
	answer, err := heads.BranchHeads(ctx, owner, repo, slices.Compact(branches))
	if err != nil {
		slog.WarnContext(ctx, "template poll could not ask a repository where its branches point", "repository", owner+"/"+repo, "error", err)
		return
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
			_, err := service.queueTemplateSync(ctx, tx, enqueuer, fresh, fresh.SourceRef, templatePollActor, head)
			return err
		}); err != nil {
			slog.WarnContext(ctx, "template poll could not queue a sync", "template_id", template.ID, "commit", head, "error", err)
		}
	}
}
