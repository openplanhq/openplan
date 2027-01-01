package domain

// The template catalogue: sources, revisions, syncs, variables.

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ValidGitHubName reports whether name can be a GitHub owner or repository
// name: letters, digits, hyphens, underscores and dots. Registration checks it
// before storing a template, and the sync again before building
// https://github.com/<owner>/<repo>.git, so both layers hold one rule. "." and
// ".." are refused: as a path segment they would change which URL is fetched.
func ValidGitHubName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}

// CleanTemplateRootPath returns a template's root path trimmed and cleaned,
// or an error when it is blank or leaves the repository. Registration checks
// it before storing a template, and every sync and run again before reading
// the checkout, since the path is joined onto a directory on disk.
func CleanTemplateRootPath(rootPath string) (string, error) {
	rootPath = strings.TrimSpace(rootPath)
	if rootPath == "" {
		return "", errors.New("root path is required")
	}
	// Longer than any system's paths. A sync hands it to a command, whose
	// arguments are bounded too.
	if len(rootPath) > 4096 {
		return "", errors.New("root path is over 4096 bytes")
	}
	rootPath = filepath.Clean(rootPath)
	if filepath.IsAbs(rootPath) || rootPath == ".." || strings.HasPrefix(rootPath, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("root path %q must stay within the repository", rootPath)
	}
	return rootPath, nil
}

// TemplateRevisionStatus identifies template revision validation state.
type TemplateRevisionStatus string

const (
	TemplateRevisionPendingValidation TemplateRevisionStatus = "pending_validation"
	TemplateRevisionValidating        TemplateRevisionStatus = "validating"
	TemplateRevisionActive            TemplateRevisionStatus = "active"
	TemplateRevisionInvalid           TemplateRevisionStatus = "invalid"
)

// Valid reports whether the status is one of the supported template revision states.
func (status TemplateRevisionStatus) Valid() bool {
	switch status {
	case TemplateRevisionPendingValidation, TemplateRevisionValidating, TemplateRevisionActive, TemplateRevisionInvalid:
		return true
	default:
		return false
	}
}

// TemplateSyncState is a sync's stored lifecycle. It is not what the sync
// shows: TemplateSyncStatus is derived from it (see LatestTemplateSync.StatusAt).
type TemplateSyncState string

const (
	TemplateSyncStatePending   TemplateSyncState = "pending"
	TemplateSyncStateRunning   TemplateSyncState = "running"
	TemplateSyncStateCompleted TemplateSyncState = "completed"
	TemplateSyncStateInvalid   TemplateSyncState = "invalid"
	TemplateSyncStateFailed    TemplateSyncState = "failed"
)

// Valid reports whether the status is one of the supported sync states.
func (status TemplateSyncState) Valid() bool {
	switch status {
	case TemplateSyncStatePending,
		TemplateSyncStateRunning,
		TemplateSyncStateCompleted,
		TemplateSyncStateInvalid,
		TemplateSyncStateFailed:
		return true
	default:
		return false
	}
}

// TemplateSyncStep is what a running sync is doing right now, for the
// people watching it. It is not a status: nothing branches on it. It is
// recorded when a step starts and kept when the sync ends, so a failed sync
// still says where it failed. The zero value is a sync that has not started a
// step.
type TemplateSyncStep string

const (
	// TemplateSyncStepSyncing is cloning the repository, parsing the
	// template it holds and saving the revision it describes.
	TemplateSyncStepSyncing TemplateSyncStep = "syncing"
)

// AllTemplateSyncSteps is every step a sync may record, in the order a
// sync takes them. The step check constraint in the migrations lists the same
// values.
var AllTemplateSyncSteps = []TemplateSyncStep{
	TemplateSyncStepSyncing,
}

// Valid reports whether the step is one a sync may record. The zero value is
// not: it is what a sync has before it records one.
func (step TemplateSyncStep) Valid() bool {
	return slices.Contains(AllTemplateSyncSteps, step)
}

// TemplateSyncErrorCode says why a sync was invalid when the cause is one a
// person commonly hits and can fix, so a client can word it as a headline and
// a next step, with the error summary as the details (#455). The values are
// API contract: never renamed or reused. The error code check constraint in
// the migrations lists the same values. The zero value is no code: a sync that
// did not fail, or failed for any other reason.
type TemplateSyncErrorCode string

const (
	// TemplateSyncRefNotFound is a ref the repository has no branch or tag of.
	TemplateSyncRefNotFound TemplateSyncErrorCode = "ref_not_found"
	// TemplateSyncRepoNotFound is a repository GitHub would not show openplan:
	// it does not exist, or it is private and openplan's GitHub App is not
	// installed on it. GitHub answers both alike.
	TemplateSyncRepoNotFound TemplateSyncErrorCode = "repo_not_found"
	// TemplateSyncRootPathNotFound is a root path that is no directory at the
	// commit the ref points at.
	TemplateSyncRootPathNotFound TemplateSyncErrorCode = "root_path_not_found"
	// TemplateSyncModuleInvalid is a module whose variables can't be read: a
	// file that does not parse, a variable declared wrongly or twice, or files
	// that take too much to read.
	TemplateSyncModuleInvalid TemplateSyncErrorCode = "module_invalid"
)

// Template is the stable logical identity tracked by template revisions.
// It exists from registration on, before any sync has produced a revision.
type Template struct {
	ID        TemplateID `json:"id"`
	TenantID  TenantID   `json:"tenant_id"`
	RepoOwner string     `json:"repo_owner"`
	RepoName  string     `json:"repo_name"`
	SourceRef string     `json:"source_ref"`
	RootPath  string     `json:"root_path"`
	// Name, Description and Tags are the latest revision's. Before the first
	// revision, Name is FallbackTemplateName, Description is empty and Tags
	// is empty.
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
	// LatestTemplateRevisionID is empty until a sync records a revision.
	LatestTemplateRevisionID TemplateRevisionID `json:"latest_template_revision_id"`
	// LatestCommitSHA and LatestCommitSubject are the latest revision's commit
	// and its subject line: what a stack installing the template gets, even
	// while a later sync fails. Both are empty until a sync records a revision.
	LatestCommitSHA     string    `json:"latest_commit_sha"`
	LatestCommitSubject string    `json:"latest_commit_subject"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
	// LatestSync is the newest sync requested for the template, nil until one
	// is. Not serialised as is: its stored status is not what a reader is
	// shown (see LatestTemplateSync.StatusAt).
	LatestSync *LatestTemplateSync `json:"-"`
}

// TemplateSyncStatus is how a template's latest sync reads to the people
// looking at the template, derived from the stored TemplateSyncState.
type TemplateSyncStatus string

const (
	TemplateSyncSyncing  TemplateSyncStatus = "syncing"
	TemplateSyncStalled  TemplateSyncStatus = "stalled"
	TemplateSyncUpToDate TemplateSyncStatus = "up_to_date"
	TemplateSyncSynced   TemplateSyncStatus = "synced"
	TemplateSyncInvalid  TemplateSyncStatus = "invalid"
	TemplateSyncFailed   TemplateSyncStatus = "failed"
)

// TemplateSyncStallsAfter is how long a sync may stay pending or running
// before it reads as stalled. Its worst-case retry chain is about 24 minutes
// (4 attempts of up to 5 minutes, with backoff doubling from 30 seconds to 5
// minutes) plus queue delay, so a sync still unfinished after 30 minutes is
// not coming back on its own.
const TemplateSyncStallsAfter = 30 * time.Minute

// LatestTemplateSync is the newest sync of a template, as stored.
type LatestTemplateSync struct {
	Status TemplateSyncState
	// SourceRef is the ref synced: the template's own, or another ref of
	// its path a register named, whose commit never becomes latest (#747).
	SourceRef    string
	ErrorSummary string
	// ErrorCode is an invalid sync's common cause, when it has one.
	ErrorCode         TemplateSyncErrorCode
	ResolvedCommitSHA string
	RequestedAt       time.Time
	// CompletedAt is zero until the sync ends.
	CompletedAt time.Time
	// UpToDate is true when the sync completed and found nothing new: it made
	// no revision, and no earlier one the template's latest.
	UpToDate bool
}

// StatusAt is the sync's status as shown at now. Stalled is derived here,
// never stored: the row stays pending or running.
func (sync LatestTemplateSync) StatusAt(now time.Time) TemplateSyncStatus {
	switch sync.Status {
	case TemplateSyncStatePending, TemplateSyncStateRunning:
		if now.Sub(sync.RequestedAt) >= TemplateSyncStallsAfter {
			return TemplateSyncStalled
		}
		return TemplateSyncSyncing
	case TemplateSyncStateCompleted:
		if sync.UpToDate {
			return TemplateSyncUpToDate
		}
		return TemplateSyncSynced
	case TemplateSyncStateInvalid:
		return TemplateSyncInvalid
	case TemplateSyncStateFailed:
		return TemplateSyncFailed
	}
	// The status check constraint admits no other status; were one stored,
	// failed is the reading that asks for another sync.
	return TemplateSyncFailed
}

// SyncDue reports whether the template poll should sync the template, whose
// branch names head now: not when head is already its latest revision, nor
// while a sync is under way, nor when its newest sync already synced or found
// invalid head on the template's own ref. A sync that failed or stalled is
// infrastructure's doing, so head is worth another try.
func (template Template) SyncDue(head string, now time.Time) bool {
	if head == template.LatestCommitSHA {
		return false
	}
	sync := template.LatestSync
	if sync == nil {
		return true
	}
	switch sync.StatusAt(now) {
	case TemplateSyncSyncing:
		return false
	case TemplateSyncFailed, TemplateSyncStalled:
		return true
	case TemplateSyncSynced, TemplateSyncUpToDate, TemplateSyncInvalid:
		// Finished: due unless it was head, on this ref.
	}
	return sync.SourceRef != template.SourceRef || sync.ResolvedCommitSHA != head
}

// FallbackTemplateName names a template whose source does not name itself:
// the last element of its root path, or the repository name for a template
// at the repository root.
func FallbackTemplateName(repoName string, rootPath string) string {
	base := filepath.Base(filepath.Clean(rootPath))
	if base == "." || base == string(filepath.Separator) || base == "" {
		return repoName
	}
	return base
}

// TemplateRevision is one resolved GitHub-sourced Terraform template revision.
type TemplateRevision struct {
	ID                TemplateRevisionID `json:"id"`
	TenantID          TenantID           `json:"tenant_id"`
	TemplateID        TemplateID         `json:"template_id"`
	RepoOwner         string             `json:"repo_owner"`
	RepoName          string             `json:"repo_name"`
	SourceRef         string             `json:"source_ref"`
	ResolvedCommitSHA string             `json:"resolved_commit_sha"`
	CommitSubject     string             `json:"commit_subject"`
	// ContentHash is a hash of everything the template is made of at the
	// commit: two revisions with the same one are the same template, whatever
	// their commits. Empty on a revision synced before openplan kept it, which
	// says nothing.
	ContentHash string                 `json:"content_hash"`
	RootPath    string                 `json:"root_path"`
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	Tags        []string               `json:"tags"`
	Status      TemplateRevisionStatus `json:"status"`
	CreatedAt   time.Time              `json:"created_at"`
	// InLatestHistory is whether the commit is in the history of the latest
	// revision's commit, or of a later one on its branch that left the
	// template the same. Nil is not known, which a revision of the
	// template's own ref stays: only one from another ref needs asking.
	InLatestHistory *bool `json:"in_latest_history"`
}

// TemplateSync is one sync of a template: cloning its repository at its ref
// and recording the revision it describes.
type TemplateSync struct {
	ID       TemplateSyncID `json:"id"`
	TenantID TenantID       `json:"tenant_id"`
	// TemplateID is the template synced. It is empty on
	// syncs made before templates were created at registration.
	TemplateID         TemplateID         `json:"template_id"`
	RepoOwner          string             `json:"repo_owner"`
	RepoName           string             `json:"repo_name"`
	SourceRef          string             `json:"source_ref"`
	RootPath           string             `json:"root_path"`
	Status             TemplateSyncState  `json:"status"`
	Step               TemplateSyncStep   `json:"step"`
	TemplateRevisionID TemplateRevisionID `json:"template_revision_id"`
	ResolvedCommitSHA  string             `json:"resolved_commit_sha"`
	RequestedBy        UserID             `json:"requested_by"`
	RequestedAt        time.Time          `json:"requested_at"`
	// CompletedAt is omitted from JSON until the sync ends.
	CompletedAt  time.Time `json:"completed_at,omitzero"`
	ErrorSummary string    `json:"error_summary"`
}

// MaxVariableTypeBytes bounds a variable's type. The longest of 23,770 in
// public modules is 34 KiB (2027-01-01).
const MaxVariableTypeBytes = 64 << 10

// TemplateVariable is inferred from Terraform root module variables.
type TemplateVariable struct {
	TemplateRevisionID TemplateRevisionID `json:"template_revision_id"`
	Name               string             `json:"name"`
	TypeExpression     string             `json:"type_expression"`
	Description        string             `json:"description"`
	Required           bool               `json:"required"`
	HasDefault         bool               `json:"has_default"`
	Sensitive          bool               `json:"sensitive"`
	HasValidation      bool               `json:"has_validation"`
}
