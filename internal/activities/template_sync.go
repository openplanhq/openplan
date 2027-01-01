package activities

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/githubapp"
	"github.com/vishu42/openplan/internal/githubrepo"
	"github.com/vishu42/openplan/internal/logging"
	"github.com/vishu42/openplan/internal/runner"
	"github.com/zclconf/go-cty/cty"
	"go.temporal.io/sdk/temporal"
	"gopkg.in/yaml.v3"
)

type TemplateSyncStore interface {
	RecordTemplateSyncStatus(context.Context, domain.TemplateSyncStatusActivityInput) error
	RecordTemplateSyncStep(context.Context, domain.TemplateSyncStepActivityInput) error
	// RecordSyncedTemplateRevision records what the sync read: the revision,
	// whose ID the store assigns, and the sync, completed. It fails wrapping
	// os.ErrNotExist when the template no longer exists.
	RecordSyncedTemplateRevision(context.Context, domain.TemplateSyncID, domain.TemplateRevision, []domain.TemplateVariable) (domain.TemplateRevision, error)
	// RevisionsFromOtherRefs is the last commit a sync found the template to be
	// as in its latest revision, empty when it has none, and the commits of its
	// revisions from other refs than its own.
	RevisionsFromOtherRefs(ctx context.Context, tenantID domain.TenantID, templateID domain.TemplateID) (read string, commits []string, err error)
	// RecordInLatestHistory records, by commit, which of the template's
	// revisions read's history has, unless the branch was read again since.
	RecordInLatestHistory(ctx context.Context, tenantID domain.TenantID, templateID domain.TemplateID, read string, answers map[string]bool) error
}

type TemplateSyncActivities struct {
	store TemplateSyncStore
	// git clones as the api's own user. Tests build it on a fake executor:
	// the subprocess is the only part they stand in for.
	git      *runner.LocalGitRunner
	tempRoot string
	tokens   githubrepo.TokenSource
	// readTemplate reads the template at rootPath of the clone at repoPath, in
	// a process of its own.
	readTemplate func(ctx context.Context, repoPath, rootPath, repoName string) (templateContents, error)
}

type TemplateSyncOption func(*TemplateSyncActivities)

// WithTemplateSyncTokenSource authenticates source fetches against private
// repositories. Without it, only public repositories can be registered.
func WithTemplateSyncTokenSource(tokens githubrepo.TokenSource) TemplateSyncOption {
	return func(activities *TemplateSyncActivities) {
		activities.tokens = tokens
	}
}

func NewTemplateSyncActivities(store TemplateSyncStore, options ...TemplateSyncOption) *TemplateSyncActivities {
	activities := &TemplateSyncActivities{
		store:        store,
		git:          runner.NewLocalGitRunner(),
		readTemplate: newTemplateReader().read,
	}
	for _, option := range options {
		option(activities)
	}
	return activities
}

func (activities *TemplateSyncActivities) RecordTemplateSyncStatus(ctx context.Context, input domain.TemplateSyncStatusActivityInput) error {
	if err := activities.store.RecordTemplateSyncStatus(ctx, input); err != nil {
		return fmt.Errorf("record template sync status: %w", err)
	}
	return nil
}

func (activities *TemplateSyncActivities) RecordTemplateSyncStep(ctx context.Context, input domain.TemplateSyncStepActivityInput) error {
	if err := activities.store.RecordTemplateSyncStep(ctx, input); err != nil {
		return fmt.Errorf("record template sync step: %w", err)
	}
	return nil
}

// SyncTemplate reads the template at the sync's ref and records what it found,
// completing the sync.
//
// Every failure is an error, and whether Temporal retries it is the error's
// to say: one no retry can fix, because the sync's input, its repository or
// the template there is wrong, is an invalidTemplate, and the workflow records
// the sync invalid, with its code; any other is retried under the workflow's
// retry policy and fails the sync once the attempts run out.
func (activities *TemplateSyncActivities) SyncTemplate(ctx context.Context, input domain.TemplateSyncActivityInput) (_ domain.TemplateSyncActivityOutput, err error) {
	// Set once the clone has a path; every error leaves through
	// activityError, which takes that path out of it.
	var repoPath string
	defer func() { err = activityError(repoPath, err) }()

	// The sync never creates a template, so without one it has nothing to
	// write into. Checked first, so such a sync clones nothing.
	if input.TemplateID == "" {
		return domain.TemplateSyncActivityOutput{}, invalidTemplate("", "sync names no template to write into")
	}
	rootPath, err := domain.CleanTemplateRootPath(input.RootPath)
	if err != nil {
		return domain.TemplateSyncActivityOutput{}, invalidTemplate("", "%v", err)
	}

	workspace, err := os.MkdirTemp(activities.tempRoot, "openplan-template-sync-*")
	if err != nil {
		// The path it could not make is the api host's, which the sync's
		// readers have no business seeing: the cause alone.
		if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
			err = pathErr.Err
		}
		return domain.TemplateSyncActivityOutput{}, fmt.Errorf("create template sync workspace: %w", err)
	}
	defer os.RemoveAll(workspace)

	repoPath = filepath.Join(workspace, "repo")
	repoURL, err := githubrepo.URL(input.RepoOwner, input.RepoName)
	if err != nil {
		return domain.TemplateSyncActivityOutput{}, invalidTemplate("", "%v", err)
	}
	// Resolving a credential is best effort: the clone is the operation allowed
	// to fail, not the lookup standing in front of it. A 404 from the
	// installation endpoint cannot be told apart from a public repo nobody ever
	// needed to install the App on, and a 503 says nothing about the repository
	// at all -- so in every case the fetch proceeds with the zero credential.
	// A public repo clones fine unauthenticated, only a private one fails, and
	// cloneFailure says which cause applies.
	credential, credentialErr := githubrepo.Credential(ctx, activities.tokens, input.RepoOwner, input.RepoName)
	if err := activities.git.Clone(ctx, repoURL, input.SourceRef, repoPath, credential); err != nil {
		return domain.TemplateSyncActivityOutput{}, cloneFailure(input, err, !credential.Empty(), credentialErr)
	}

	head, err := activities.git.ResolveHead(ctx, repoPath)
	if err != nil {
		return domain.TemplateSyncActivityOutput{}, invalidTemplate("", "resolve repository head: %v", err)
	}
	resolvedSHA := head.SHA
	if resolvedSHA == "" {
		return domain.TemplateSyncActivityOutput{}, invalidTemplate("", "resolve repository head: empty commit sha")
	}

	template, err := activities.readTemplate(logging.With(ctx, slog.String("template_id", string(input.TemplateID))), repoPath, rootPath, input.RepoName)
	if err != nil {
		return domain.TemplateSyncActivityOutput{}, err
	}
	folders := template.Folders
	if template.FoldersUnknown != "" {
		// A missed update is worse than a false one. The reason can hold a name
		// of any length from the template.
		slog.InfoContext(ctx, "can't tell which files the template reads, so the whole repository counts", "template_id", input.TemplateID, "reason", fmt.Sprintf("%.300s", template.FoldersUnknown))
		folders = []string{"."}
	}
	contentHash, err := activities.git.ContentHash(ctx, repoPath, folders)
	if err != nil {
		return domain.TemplateSyncActivityOutput{}, fmt.Errorf("hash what the template is made of: %w", err)
	}

	templateRevision := domain.TemplateRevision{
		TenantID:          input.TenantID,
		TemplateID:        input.TemplateID,
		RepoOwner:         input.RepoOwner,
		RepoName:          input.RepoName,
		SourceRef:         input.SourceRef,
		ResolvedCommitSHA: resolvedSHA,
		CommitSubject:     cleanCommitSubject(head.Subject),
		ContentHash:       contentHash,
		RootPath:          rootPath,
		Name:              template.Metadata.Name,
		Description:       template.Metadata.Description,
		Tags:              template.Metadata.Tags,
		Status:            domain.TemplateRevisionActive,
	}
	persisted, err := activities.store.RecordSyncedTemplateRevision(ctx, input.SyncID, templateRevision, template.Variables)
	// Deleted while this sync ran. Retrying can only fail the same way.
	if errors.Is(err, os.ErrNotExist) {
		return domain.TemplateSyncActivityOutput{}, invalidTemplate("", "template was deleted")
	}
	if err != nil {
		return domain.TemplateSyncActivityOutput{}, fmt.Errorf("persist synced template revision: %w", err)
	}
	// The sync is recorded: what is left unanswered here stays not known until
	// the next one, and must not fail it.
	if err := activities.recordLatestHistory(ctx, input, repoPath, credential); err != nil {
		slog.WarnContext(ctx, "template sync could not tell which revisions the latest contains", "template_id", input.TemplateID, "error", err)
	}

	return domain.TemplateSyncActivityOutput{
		Recorded:           true,
		TemplateRevisionID: persisted.ID,
		ResolvedCommitSHA:  persisted.ResolvedCommitSHA,
	}, nil
}

// templateFoldersTimeout bounds the work a template can ask for before it
// counts as the whole repository. A real one takes milliseconds.
const templateFoldersTimeout = 5 * time.Second

// latestHistoryTimeout bounds a sync's look at its branch's history. One of
// 170,000 commits took 13 seconds (2026-12-23).
const latestHistoryTimeout = 2 * time.Minute

// syncReportMargin is what that look leaves of the activity's own time, so the
// sync, recorded by then, reports before Temporal gives the attempt up and
// runs it again. It covers a git that is slow to stop (10 seconds).
const syncReportMargin = 30 * time.Second

// recordLatestHistory records which of the template's revisions from other refs
// are merged into the branch its latest came from, so a stack on one that was
// can be told of newer ones (#978). A template with none, which is most, fetches
// nothing. The clone may be of another ref, and a retry's of a later commit than
// the sync recorded, so the history asked for is that of the commit the store
// names, never the clone's HEAD.
func (activities *TemplateSyncActivities) recordLatestHistory(ctx context.Context, input domain.TemplateSyncActivityInput, repoPath string, credential runner.GitCredential) error {
	until := time.Now().Add(latestHistoryTimeout)
	if deadline, ok := ctx.Deadline(); ok && deadline.Add(-syncReportMargin).Before(until) {
		until = deadline.Add(-syncReportMargin)
	}
	ctx, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	read, commits, err := activities.store.RevisionsFromOtherRefs(ctx, input.TenantID, input.TemplateID)
	if err != nil || read == "" || len(commits) == 0 {
		return err
	}
	answers, err := activities.git.InHistory(ctx, repoPath, read, commits, credential)
	if err != nil {
		return err
	}
	return activities.store.RecordInLatestHistory(ctx, input.TenantID, input.TemplateID, read, answers)
}

// maxCommitSubjectRunes keeps every real subject whole (convention is 50 to 72
// characters) while bounding one a hostile template makes megabytes long.
const maxCommitSubjectRunes = 500

// cleanCommitSubject turns a commit's subject into one line fit to store and
// show. It is the template author's text, and the template is untrusted: a NUL
// would fail the Postgres insert, invalid UTF-8 likewise, and a bidi override
// would reverse how the text after it reads, the SHA shown beside it included.
func cleanCommitSubject(raw string) string {
	subject := strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Bidi_Control, r):
			return -1
		case unicode.IsControl(r):
			return ' '
		}
		return r
	}, strings.ToValidUTF8(raw, "\ufffd"))
	subject = strings.Join(strings.Fields(subject), " ")
	if runes := []rune(subject); len(runes) > maxCommitSubjectRunes {
		subject = string(runes[:maxCommitSubjectRunes-1]) + "…"
	}
	return subject
}

// cloneFailure is why the clone failed, read from what git printed, so the
// cause, and the only advice given with it, are those of the step that failed
// (#455): a branch missing from a public repository says nothing about the
// GitHub App.
func cloneFailure(input domain.TemplateSyncActivityInput, err error, authenticated bool, credentialErr error) error {
	clone := fmt.Sprintf("clone repository %s/%s at %q", input.RepoOwner, input.RepoName, input.SourceRef)
	code := cloneFailureCode(err, authenticated)
	switch {
	// The repository answered, so the credential, and a lookup of it that
	// failed, are beside the point: no retry brings the ref into being.
	case code == domain.TemplateSyncRefNotFound:
		return invalidTemplate(code, "%s: %v", clone, err)
	// Nor does one shorten a file's name that this system can't create.
	case nameTooLong(err):
		return invalidTemplate("", "%s: %v", clone, err)
	// A clone that failed while the token lookup was also failing is
	// infrastructure, not a bad sync, so Temporal retries it.
	case transientCredentialFailure(credentialErr):
		return fmt.Errorf("%s: %w%s", clone, err, unauthenticatedFetchHint(credentialErr, input.RepoOwner, input.RepoName))
	case code == domain.TemplateSyncRepoNotFound:
		return invalidTemplate(code, "%s: %v%s", clone, err, unauthenticatedFetchHint(credentialErr, input.RepoOwner, input.RepoName))
	}
	// A cause git's lines don't name, such as the network, a GitHub outage or
	// a timeout, says nothing about the sync and may clear by itself, so
	// Temporal retries it too (#916).
	return fmt.Errorf("%s: %w", clone, err)
}

// cloneFailureCode reads a failed clone's cause from git's own lines, which
// it prints in English: the api runs git with no locale set (see
// processEnvironment). The repository's are git's words for an HTTP 404, and
// for a 401 when no credential was sent; sent one, a 401 is the credential's
// fault, not the repository's.
func cloneFailureCode(err error, authenticated bool) domain.TemplateSyncErrorCode {
	gitErr, ok := errors.AsType[*runner.GitCommandError](err)
	if !ok {
		return ""
	}
	for line := range strings.Lines(gitErr.Output) {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "fatal: Remote branch ") && strings.HasSuffix(line, " not found in upstream origin"):
			return domain.TemplateSyncRefNotFound
		case strings.HasPrefix(line, "fatal: repository '") && strings.HasSuffix(line, "' not found"),
			!authenticated && strings.HasPrefix(line, "fatal: Authentication failed for '"):
			return domain.TemplateSyncRepoNotFound
		}
	}
	return ""
}

// nameTooLong reports whether a clone failed at a file's name. git passes on
// the system's words: "Filename too long" in the api's image, "File name too
// long" with another libc.
func nameTooLong(err error) bool {
	gitErr, ok := errors.AsType[*runner.GitCommandError](err)
	if !ok {
		return false
	}
	for line := range strings.Lines(gitErr.Output) {
		if strings.HasSuffix(strings.TrimSpace(line), "ame too long") {
			return true
		}
	}
	return false
}

// transientCredentialFailure reports whether a credential lookup failed for a
// reason worth retrying.
//
// Everything except a missing installation qualifies: a 503, a rate limit or a
// timeout says nothing about the repository and will likely succeed on the next
// attempt. An uninstalled App is a standing condition that no number of retries
// changes, so it stays a permanent outcome the user has to act on.
func transientCredentialFailure(cause error) bool {
	return cause != nil && !errors.Is(cause, githubapp.ErrAppNotInstalled)
}

// unauthenticatedFetchHint appends actionable guidance to a fetch that failed
// while unauthenticated, naming the reason no credential was in hand.
//
// The hint rides along with the failure that actually occurred rather than
// being raised on its own, because failing to resolve a credential is not by
// itself an error -- see the comment where SyncTemplate resolves one. It only
// becomes worth mentioning once a fetch has already failed, at which point it
// is the one thing an operator can act on.
//
// Which guidance is right depends on the cause. An uninstalled App needs an
// organization admin; a GitHub API failure needs nothing but a retry. Sending
// an operator to inspect an installation that is fine wastes the outage, so the
// two cases must not share a message.
func unauthenticatedFetchHint(cause error, owner string, repo string) string {
	switch {
	case cause == nil:
		return ""
	case errors.Is(cause, githubapp.ErrAppNotInstalled):
		return fmt.Sprintf("; the openplan GitHub App is not installed on %s/%s, so this fetch was unauthenticated -- if the repository is private, ask an organization admin to install the App", owner, repo)
	default:
		return fmt.Sprintf("; could not resolve a GitHub App token for %s/%s (%v), so this fetch was unauthenticated -- if the repository is private this is likely transient, retry", owner, repo, cause)
	}
}

// invalidSync is a sync no retry can make succeed: its input, its repository
// or the template there is wrong. code names the cause when it is a common
// one, and is empty otherwise.
type invalidSync struct {
	code    domain.TemplateSyncErrorCode
	message string
}

func (e *invalidSync) Error() string { return e.message }

func invalidTemplate(code domain.TemplateSyncErrorCode, format string, args ...any) error {
	return &invalidSync{code: code, message: fmt.Sprintf(format, args...)}
}

// activityError is err as SyncTemplate returns it. Every error is stored on
// the sync and shown to the user, so it reads relative to the repository: a
// file inside the clone loses the server-side temp path, the clone itself
// becomes ".". git and the HCL parser both put that path in messages.
//
// It is cut short: it can hold any amount of the template's text, and Temporal,
// which carries it, ends a workflow given more than it takes.
//
// An invalidSync becomes the error Temporal does not retry and the workflow
// records as the sync's reason, its code in the details. It carries no
// cause: the message already says it, and Temporal would record a cause's
// text beside it.
func activityError(repoPath string, err error) error {
	if err == nil {
		return nil
	}
	message := err.Error()
	if repoPath != "" {
		message = strings.NewReplacer(repoPath+string(filepath.Separator), "", repoPath, ".").Replace(message)
	}
	message = storable(message)
	if invalid, ok := errors.AsType[*invalidSync](err); ok {
		return temporal.NewNonRetryableApplicationError(message, domain.InvalidTemplateErrorType, nil, invalid.code)
	}
	return &repoRelativeError{message: message, err: err}
}

// storable is the start of a message, more than any person reads, without what
// Temporal or Postgres wouldn't take: a sync whose reason can't be recorded
// reads as one that was lost, and is started again.
func storable(message string) string {
	return fmt.Sprintf("%.4000s", strings.ReplaceAll(strings.ToValidUTF8(message, "\ufffd"), "\x00", ""))
}

// repoRelativeError shows the rewritten message while keeping the cause
// unwrappable, so Temporal still finds context.Canceled behind it. Temporal
// records that cause, clone path and all, under the message, which is why the
// workflow tells the sync's readers the message alone.
type repoRelativeError struct {
	message string
	err     error
}

func (e *repoRelativeError) Error() string { return e.message }
func (e *repoRelativeError) Unwrap() error { return e.err }

// checkTemplateRoot refuses a root that is not a real directory. Lstat, so a
// root committed as a symlink is refused rather than followed, even to a
// directory inside the clone.
func checkTemplateRoot(repo *os.Root, rootPath string) error {
	info, err := repo.Lstat(rootPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return errors.New("directory does not exist")
	case err != nil:
		return err
	case info.Mode()&fs.ModeSymlink != 0:
		return errors.New("is a symbolic link")
	case !info.IsDir():
		return errors.New("is not a directory")
	}
	return nil
}

// git packs a file of one repeated byte to almost nothing at any size, so a
// repository can check out more than there is memory to read. Real templates
// are far below these caps; the largest public modules found have 1.5 MiB of
// configuration (2027-01-01). The configuration files read together share one
// budget, so many of them cost no more than one may.
const (
	maxTemplateMetadataBytes = 1 << 20
	maxTemplateSourceBytes   = 10 << 20
)

var errTemplateFileTooLarge = errors.New("template file is too large")

// readTemplateFile reads name from the clone, refusing it with
// errTemplateFileTooLarge once it passes limit bytes rather than reading on.
func readTemplateFile(clone fs.FS, name string, limit int) ([]byte, error) {
	file, err := clone.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err == nil && len(body) > limit {
		return nil, errTemplateFileTooLarge
	}
	return body, err
}

type parsedTemplateMetadata struct {
	Name        string
	Description string
	Tags        []string
}

func readTemplateMetadata(clone fs.FS, rootPath string, repoName string) (parsedTemplateMetadata, error) {
	metadata := parsedTemplateMetadata{Name: domain.FallbackTemplateName(repoName, rootPath)}
	body, err := readTemplateFile(clone, path.Join(rootPath, "template.yaml"), maxTemplateMetadataBytes)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return metadata, nil
	case errors.Is(err, errTemplateFileTooLarge):
		return parsedTemplateMetadata{}, fmt.Errorf("template.yaml is over %d MiB", maxTemplateMetadataBytes>>20)
	case err != nil:
		return parsedTemplateMetadata{}, err
	}

	var fileMetadata struct {
		Name        string   `yaml:"name"`
		Description string   `yaml:"description"`
		Tags        []string `yaml:"tags"`
	}
	if err := yaml.Unmarshal(body, &fileMetadata); err != nil {
		return parsedTemplateMetadata{}, err
	}
	if name := strings.TrimSpace(fileMetadata.Name); name != "" {
		metadata.Name = name
	}
	metadata.Description = strings.TrimSpace(fileMetadata.Description)
	metadata.Tags = cleanTags(fileMetadata.Tags)
	// Postgres stores none.
	if strings.ContainsRune(metadata.Name+metadata.Description+strings.Join(metadata.Tags, ""), 0) {
		return parsedTemplateMetadata{}, errors.New("template.yaml holds a NUL character")
	}
	return metadata, nil
}

func cleanTags(tags []string) []string {
	cleaned := make([]string, 0, len(tags))
	seen := make(map[string]struct{}, len(tags))
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		if _, ok := seen[tag]; ok {
			continue
		}
		seen[tag] = struct{}{}
		cleaned = append(cleaned, tag)
	}
	return cleaned
}

// inferTemplateVariables reads the root module's variables the way tofu does:
// each override file's blocks merged, in order, into the variables the primary
// files declare.
func inferTemplateVariables(clone fs.FS, rootPath string) ([]domain.TemplateVariable, error) {
	entries, err := fs.ReadDir(clone, rootPath)
	if err != nil {
		return nil, err
	}

	variablesByName := map[string]domain.TemplateVariable{}
	budget := maxTemplateSourceBytes
	for _, file := range configFiles(entries) {
		source, body, err := parseConfig(clone, path.Join(rootPath, file.name), &budget)
		if err != nil {
			return nil, err
		}

		content, _, diags := body.PartialContent(variableFileSchema())
		if diags.HasErrors() {
			return nil, fmt.Errorf("%s: %s", file.name, diags.Error())
		}
		for _, block := range content.Blocks {
			variableName := block.Labels[0]
			variable, declared := variablesByName[variableName]
			switch {
			case declared && !file.override:
				return nil, fmt.Errorf("duplicate variable %q", variableName)
			case !declared && file.override:
				return nil, fmt.Errorf("%s variable %q: no primary file declares it, so there is nothing to override", file.name, variableName)
			case !declared:
				variable = domain.TemplateVariable{Name: variableName, Required: true}
			}
			variable, err = applyVariableBlock(variable, block, source, file.override)
			if err != nil {
				return nil, fmt.Errorf("%s variable %q: %w", file.name, variableName, err)
			}
			variablesByName[variableName] = variable
		}
	}

	variables := make([]domain.TemplateVariable, 0, len(variablesByName))
	for _, variable := range variablesByName {
		variables = append(variables, variable)
	}
	sort.Slice(variables, func(i int, j int) bool {
		return variables[i].Name < variables[j].Name
	})
	return variables, nil
}

// parseConfig reads and parses one of the template's files, in JSON syntax when
// its name ends in .json, as tofu does, and in native syntax otherwise. It
// takes the file's size off budget.
func parseConfig(clone fs.FS, name string, budget *int) ([]byte, hcl.Body, error) {
	source, err := readTemplateFile(clone, name, *budget)
	if errors.Is(err, errTemplateFileTooLarge) {
		return nil, nil, fmt.Errorf("the .tf, .tf.json, .tofu and .tofu.json files are over %d MiB together", maxTemplateSourceBytes>>20)
	}
	if err != nil {
		return nil, nil, err
	}
	*budget -= len(source)
	parser := hclparse.NewParser()
	parse := parser.ParseHCL
	if strings.HasSuffix(name, ".json") {
		parse = parser.ParseJSON
	}
	parsed, diags := parse(source, name)
	if diags.HasErrors() {
		return nil, nil, fmt.Errorf("%s: %s", path.Base(name), diags.Error())
	}
	return source, parsed.Body, nil
}

// configFile is a file of the root module that tofu reads as configuration.
type configFile struct {
	name     string
	override bool
}

// tofuForms maps each extension tofu shares with Terraform to tofu's own form
// of it. tofu reads a file in its own form instead of the file of the same base
// name in the shared one, so a template can carry one for each tool.
var tofuForms = map[string]string{".tf": ".tofu", ".tf.json": ".tofu.json"}

// configFiles picks the configuration files from a root module's directory
// entries as tofu 1.12 does (configs.Parser.dirFiles), in the order it merges
// them: the primary files, then the override files (override.tf and
// *_override.tf in any of the four forms), each in name order. It skips hidden
// files, and a .tf or .tf.json file whose .tofu or .tofu.json namesake is
// there. tofu also skips editor backups (a trailing ~, emacs's #name#), but
// no such name can end in a configuration extension.
func configFiles(entries []fs.DirEntry) []configFile {
	isFile := map[string]bool{}
	for _, entry := range entries {
		isFile[entry.Name()] = !entry.IsDir()
	}
	var primary, override []configFile
	for _, entry := range entries {
		name := entry.Name()
		extension := configExtension(name)
		base := strings.TrimSuffix(name, extension)
		tofuForm, shared := tofuForms[extension]
		switch {
		case entry.IsDir(), extension == "", strings.HasPrefix(name, "."):
			continue
		case shared && isFile[base+tofuForm]:
			continue
		case base == "override", strings.HasSuffix(base, "_override"):
			override = append(override, configFile{name: name, override: true})
		default:
			primary = append(primary, configFile{name: name})
		}
	}
	return append(primary, override...)
}

// configExtension is the extension tofu reads name's configuration by, or ""
// when tofu does not read it as configuration.
func configExtension(name string) string {
	for _, extension := range []string{".tf", ".tf.json", ".tofu", ".tofu.json"} {
		if strings.HasSuffix(name, extension) {
			return extension
		}
	}
	return ""
}

func variableFileSchema() *hcl.BodySchema {
	return &hcl.BodySchema{
		Blocks: []hcl.BlockHeaderSchema{
			{Type: "variable", LabelNames: []string{"name"}},
		},
	}
}

func variableBlockSchema() *hcl.BodySchema {
	return &hcl.BodySchema{
		Attributes: []hcl.AttributeSchema{
			{Name: "type"},
			{Name: "description"},
			{Name: "default"},
			{Name: "sensitive"},
		},
		Blocks: []hcl.BlockHeaderSchema{
			{Type: "validation"},
		},
	}
}

// applyVariableBlock lays block over variable the way tofu merges a variable:
// each attribute block sets replaces variable's, and a default, even null,
// makes it optional. A primary file's block is laid over a new required
// variable; an override file's over the variable as merged so far.
func applyVariableBlock(variable domain.TemplateVariable, block *hcl.Block, source []byte, override bool) (domain.TemplateVariable, error) {
	content, _, diags := block.Body.PartialContent(variableBlockSchema())
	if diags.HasErrors() {
		return domain.TemplateVariable{}, errors.New(diags.Error())
	}

	if attr, ok := content.Attributes["type"]; ok {
		typeExpression, err := typeExpressionSource(attr, source)
		if err != nil {
			return domain.TemplateVariable{}, fmt.Errorf("type: %w", err)
		}
		variable.TypeExpression = strings.TrimSpace(typeExpression)
	}
	if attr, ok := content.Attributes["description"]; ok {
		description, err := hclStringValue(attr)
		if err != nil {
			return domain.TemplateVariable{}, fmt.Errorf("description: %w", err)
		}
		// Postgres stores no NUL, and nothing depends on one here.
		variable.Description = strings.ReplaceAll(description, "\x00", "")
	}
	if _, ok := content.Attributes["default"]; ok {
		variable.HasDefault = true
		variable.Required = false
	}
	if attr, ok := content.Attributes["sensitive"]; ok {
		sensitive, err := hclBoolValue(attr)
		if err != nil {
			return domain.TemplateVariable{}, fmt.Errorf("sensitive: %w", err)
		}
		variable.Sensitive = sensitive
	}
	// The schema's only blocks are validation blocks, which tofu refuses to
	// merge: an override file holding one fails instead.
	if len(content.Blocks) > 0 {
		if override {
			return domain.TemplateVariable{}, errors.New(`override files cannot override "validation" blocks`)
		}
		variable.HasValidation = true
	}
	return variable, nil
}

// typeExpressionSource is the text of a variable's type expression. In native
// syntax that is the expression's own source; JSON has no expressions, so
// tofu reads the type from a string holding that text, and refuses any other
// value.
func typeExpressionSource(attr *hcl.Attribute, source []byte) (string, error) {
	if _, native := attr.Expr.(hclsyntax.Expression); native {
		return string(attr.Expr.Range().SliceBytes(source)), nil
	}
	return hclStringValue(attr)
}

func hclStringValue(attr *hcl.Attribute) (string, error) {
	value, diags := attr.Expr.Value(nil)
	if diags.HasErrors() {
		return "", errors.New(diags.Error())
	}
	if value.IsNull() {
		return "", errors.New("must not be null")
	}
	if value.Type() != cty.String {
		return "", fmt.Errorf("must be a string, got %s", value.Type().FriendlyName())
	}
	return value.AsString(), nil
}

func hclBoolValue(attr *hcl.Attribute) (bool, error) {
	value, diags := attr.Expr.Value(nil)
	if diags.HasErrors() {
		return false, errors.New(diags.Error())
	}
	if value.IsNull() {
		return false, errors.New("must not be null")
	}
	if value.Type() != cty.Bool {
		return false, fmt.Errorf("must be a bool, got %s", value.Type().FriendlyName())
	}
	return value.True(), nil
}
