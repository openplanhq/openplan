package activities

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vishu42/openplan/internal/config"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/logsink"
	"github.com/vishu42/openplan/internal/runner"
	"github.com/vishu42/openplan/internal/runseal"
	"github.com/vishu42/openplan/internal/sandbox"
	"github.com/vishu42/openplan/internal/workloadidentity"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
)

type StatusRecorder interface {
	// RecordTemplateRunStatus persists one workflow status transition for a run.
	RecordTemplateRunStatus(context.Context, domain.TemplateRunStatusActivityInput) error
	// RecordTemplateRunStep persists the step a running run has started.
	RecordTemplateRunStep(context.Context, domain.TemplateRunStepActivityInput) error
	// RecordTemplateRunEvent persists something a running run did to its
	// stack template.
	RecordTemplateRunEvent(context.Context, domain.TemplateRunEventActivityInput) error
}

// PlanArtifactStore keeps each run's encrypted saved plan between its plan
// phase and its apply phase.
type PlanArtifactStore interface {
	PutPlan(ctx context.Context, tenantID domain.TenantID, runID domain.TemplateRunID, sealed []byte) error
	GetPlan(ctx context.Context, tenantID domain.TenantID, runID domain.TemplateRunID) ([]byte, error)
	DeletePlan(ctx context.Context, tenantID domain.TenantID, runID domain.TemplateRunID) error
}

// PlanChangesStore keeps a run's plan's resource changes, masked, between the
// executor that read them and the control plane that records them.
type PlanChangesStore interface {
	PutPlanChanges(ctx context.Context, tenantID domain.TenantID, runID domain.TemplateRunID, body []byte) error
}

// TemplateRunLogStore persists output produced by a template run.
type TemplateRunLogStore interface {
	// PutTemplateRunLog stores the output for a run phase and returns the
	// metadata row describing it.
	PutTemplateRunLog(ctx context.Context, tenantID domain.TenantID, runID domain.TemplateRunID, name string, body io.Reader) (domain.TemplateRunLog, error)
}

type CredentialReader interface {
	// ListCredentialsForStackTemplate returns encrypted credentials inherited by a template.
	ListCredentialsForStackTemplate(context.Context, domain.TenantID, domain.StackTemplateID) ([]domain.Credential, error)
	// ConnectedAWSConnectionsForStackTemplate returns the connected AWS
	// connections a template's runs sign in with: its stack's and its own,
	// either nil.
	ConnectedAWSConnectionsForStackTemplate(context.Context, domain.TenantID, domain.StackTemplateID) (stack, template *domain.AWSConnection, err error)
}

type CredentialDecryptor interface {
	// Decrypt opens one stored credential. Only the control plane holds the key.
	Decrypt(string) (string, error)
}

// artifactsGroup is the group, openplan, that Dockerfile.executor and
// Dockerfile.api share the filesystem artifact store through. A storage
// sandbox's user joins it to write there.
const artifactsGroup = 10001

// TemplateRunActivities are the execution activities. Each runs its body in a
// sandbox of its own through sandbox; what stays here is our code alone: the
// run keys, the opened inputs, the log spool and the heartbeat.
type TemplateRunActivities struct {
	sandbox    sandbox.Runner
	workspaces sandbox.Workspaces
	// store is the artifact store's configuration, passed only into the
	// sandboxes that run no tenant code: UploadLog, UploadPlan, DownloadPlan.
	store config.ArtifactStoreConfig
	// plans deletes an applied run's saved plan, from here: CleanupWorkspace
	// runs no tenant code.
	plans PlanArtifactStore
	// keys holds each in-flight run's private sealing key. It never enters a
	// sandbox.
	keys *runseal.KeyRing
	// heartbeat reports liveness to Temporal. Tests replace it; a zero value
	// means recordActivityHeartbeat, which is a no-op off an activity context.
	heartbeat func(context.Context)
	// heartbeatInterval overrides domain.TerraformHeartbeatInterval in tests
	// that cannot wait twenty seconds for a tick.
	heartbeatInterval time.Duration
	// live is where RunTerraform publishes each command's spool as it grows,
	// from this process: the sandbox never holds the Valkey credential. Nil
	// leaves live logs off.
	live logsink.Stream
}

// NewTemplateRunActivities constructs the execution activities. A nil keys
// gets a fresh ring.
func NewTemplateRunActivities(runner sandbox.Runner, workspaces sandbox.Workspaces, store config.ArtifactStoreConfig, plans PlanArtifactStore, keys *runseal.KeyRing) *TemplateRunActivities {
	if keys == nil {
		keys = runseal.NewKeyRing()
	}
	return &TemplateRunActivities{sandbox: runner, workspaces: workspaces, store: store, plans: plans, keys: keys}
}

// WithLiveLogs publishes each command's output live to stream. A nil stream
// leaves live logs off; only tests pass nil, since the executor will not start
// without its Valkey.
func (activities *TemplateRunActivities) WithLiveLogs(stream logsink.Stream) *TemplateRunActivities {
	activities.live = stream
	return activities
}

// PrepareWorkspace lays out the run's directory and makes the run's sealing
// key. Temporal's session pins every later activity of the run to this
// process, so this key is the one that opens what the control plane seals.
func (activities *TemplateRunActivities) PrepareWorkspace(_ context.Context, input domain.PrepareWorkspaceActivityInput) (domain.PrepareWorkspaceActivityOutput, error) {
	workspace, err := activities.workspaces.Prepare(string(input.TenantID), string(input.RunID))
	if err != nil {
		return domain.PrepareWorkspaceActivityOutput{}, fmt.Errorf("prepare the run's workspace: %w", err)
	}
	publicKey, err := activities.keys.Generate(domain.RunKeyID(input.TenantID, input.RunID))
	if err != nil {
		return domain.PrepareWorkspaceActivityOutput{}, errors.Join(err, activities.workspaces.Remove(string(input.TenantID), string(input.RunID)))
	}
	return domain.PrepareWorkspaceActivityOutput{WorkspacePath: workspace, PublicKey: publicKey}, nil
}

// CleanupWorkspace deletes the run's directory and, on the apply phase, its
// saved plan. The run is found from its identity, never from the path in the
// input, so this only ever removes a run directory under the run root.
func (activities *TemplateRunActivities) CleanupWorkspace(ctx context.Context, input domain.CleanupWorkspaceActivityInput) error {
	var errs []error
	if err := activities.workspaces.Remove(string(input.TenantID), string(input.RunID)); err != nil {
		errs = append(errs, fmt.Errorf("remove the run's workspace: %w", err))
	}
	if input.DeletePlan && activities.plans != nil {
		if err := activities.plans.DeletePlan(ctx, input.TenantID, input.RunID); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// FetchSource checks the template source out into the run's workspace, in a
// sandbox with the repository's read-only token.
func (activities *TemplateRunActivities) FetchSource(ctx context.Context, input domain.FetchSourceActivityInput) (domain.FetchSourceActivityOutput, error) {
	rootPath, err := domain.CleanTemplateRootPath(input.RootPath)
	if err != nil {
		return domain.FetchSourceActivityOutput{}, fmt.Errorf("source root path: %w", err)
	}
	workspace, err := activities.workspaces.Workspace(string(input.TenantID), string(input.RunID))
	if err != nil {
		return domain.FetchSourceActivityOutput{}, err
	}
	repoURL, err := gitHubRepoURL(input.RepoOwner, input.RepoName)
	if err != nil {
		return domain.FetchSourceActivityOutput{}, err
	}
	// Best effort on the control plane: an empty token fetches
	// unauthenticated, with FetchHint explaining why should that fail.
	var token string
	if len(input.SealedToken) > 0 {
		if err := activities.keys.Open(domain.RunKeyID(input.TenantID, input.RunID), input.SealedToken, &token); err != nil {
			return domain.FetchSourceActivityOutput{}, fmt.Errorf("open source token: %w", err)
		}
	}
	sourcePath := filepath.Join(workspace, "source")
	terraformPath := filepath.Clean(filepath.Join(sourcePath, rootPath))
	// The commit is what the revision means, so it is what runs; the ref is
	// the fallback only for runs queued before the commit was threaded
	// through.
	_, err = activities.sandbox.Run(ctx, sandbox.Job{
		Activity: bodyFetchSource,
		Request: fetchSourceRequest{
			RepoURL: repoURL, CommitSHA: strings.TrimSpace(input.ResolvedCommitSHA), Ref: input.SourceRef,
			SourcePath: sourcePath, TerraformPath: terraformPath, Token: token,
		},
		Mounts: []sandbox.Mount{{Path: workspace}},
	}, io.Discard)
	if err != nil {
		return domain.FetchSourceActivityOutput{}, fmt.Errorf("fetch source: %w%s", activities.workspaces.Explain(string(input.TenantID), string(input.RunID), err), input.FetchHint)
	}
	return domain.FetchSourceActivityOutput{TerraformPath: terraformPath}, nil
}

// RunTerraform runs one Terraform command in a sandbox with only the run's
// cloud credentials, spooling its output, redacted and capped, to the run's
// logs/, which no tofu sandbox mounts. With live logs on, the spool is also
// published to its stream as it grows. UploadLog uploads it afterwards,
// whether or not the command succeeded.
func (activities *TemplateRunActivities) RunTerraform(ctx context.Context, input domain.RunTerraformActivityInput) (domain.RunTerraformActivityOutput, error) {
	var credentials domain.RunCredentials
	if len(input.SealedEnvironment) > 0 {
		if err := activities.keys.Open(domain.RunKeyID(input.TenantID, input.RunID), input.SealedEnvironment, &credentials); err != nil {
			return domain.RunTerraformActivityOutput{}, fmt.Errorf("open terraform credentials: %w", err)
		}
	}
	workspace, err := activities.workspaces.Workspace(string(input.TenantID), string(input.RunID))
	if err != nil {
		return domain.RunTerraformActivityOutput{}, err
	}
	path, err := within(workspace, terraformPath(input))
	if err != nil {
		return domain.RunTerraformActivityOutput{}, err
	}
	logsDir, err := activities.logsDir(input.TenantID, input.RunID, input.LogName)
	if err != nil {
		return domain.RunTerraformActivityOutput{}, err
	}
	// A changes file left by an earlier attempt of this command would be
	// uploaded as this attempt's, so it goes before the command runs.
	changesPath := filepath.Join(logsDir, changesFileName(input.LogName))
	if err := os.Remove(changesPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return domain.RunTerraformActivityOutput{}, fmt.Errorf("remove earlier plan changes: %w", err)
	}
	// The spool is appended to, so a retried command's output follows the
	// earlier attempt's: this attempt's starts where the spool ends now
	// (#537), at 0 for a spool not there yet.
	spoolPath := filepath.Join(logsDir, logsink.FileName(input.LogName))
	var start int64
	if info, err := os.Stat(spoolPath); err == nil {
		start = info.Size()
	}
	file, err := logsink.NewFileSink(logsDir).Open(logsink.FileName(input.LogName))
	if err != nil {
		return domain.RunTerraformActivityOutput{}, fmt.Errorf("open terraform log: %w", err)
	}
	secrets := redactedValues(credentials)
	spool := newRedactingWriter(newCappedWriter(file, spoolLimit), secrets)
	// The flusher tails the spool file, not the writer, so the command's
	// output never waits on Valkey, and what it publishes is already
	// redacted and capped.
	stopLive := func() {}
	if activities.live != nil {
		flusher := logsink.NewFlusher(activities.live, logsink.StreamKey(input.RunID, input.LogName), spoolPath)
		stopLive = flusher.Start(ctx)
	}

	stopHeartbeat := activities.startHeartbeat(ctx)
	data, runErr := activities.sandbox.Run(ctx, sandbox.Job{
		Activity: bodyRunTerraform,
		Request: runTerraformRequest{
			TerraformPath: path, WorkspaceName: input.WorkspaceName, Command: input.Command,
			ConfigJSON: input.ConfigJSON, Environment: credentials.Environment, IdentityToken: credentials.IdentityToken,
		},
		Mounts: []sandbox.Mount{{Path: workspace}},
	}, spool)
	closeErr := spool.Close()
	// The final flush comes before the command's error is looked at, so a
	// failed command's last lines, usually the ones that say why, are
	// published too; and before the heartbeat stops, so the seconds it may
	// spend on a slow Valkey cannot time the activity out.
	stopLive()
	stopHeartbeat()
	if runErr != nil {
		// A full workspace is the reason, whatever the command printed about
		// it, so the run leads with it: explained, the error is no longer the
		// command's own exit, and carries no message to lead with instead.
		runErr = activities.workspaces.Explain(string(input.TenantID), string(input.RunID), runErr)
		var message string
		// Only the command's own exit is explained by what it printed. A
		// sandbox that failed after an error was printed, such as one that
		// lost the command's result, failed for its own reason (#538).
		if exitedNonZero(runErr, input.Command) {
			message = printedError(spoolPath, start)
		}
		return domain.RunTerraformActivityOutput{}, terraformFailure(redactedError(runErr, secrets), closeErr, message)
	}
	if closeErr != nil {
		// What the command did stands, an apply's changes included: only its
		// log is short, and UploadLog uploads what reached the disk (#337).
		slog.WarnContext(ctx, "close terraform log", "run_id", input.RunID, "log", input.LogName, "error", closeErr)
	}
	var result runTerraformResult
	if err := json.Unmarshal(data, &result); err != nil {
		return domain.RunTerraformActivityOutput{}, fmt.Errorf("decode terraform result: %w", err)
	}
	// The changes go beside the log, where only this process writes, and
	// UploadLog takes them to the artifact store. They stay out of the
	// activity's output, so Temporal's history never holds them.
	if result.Changes != nil {
		encoded, err := json.Marshal(result.Changes)
		if err != nil {
			return domain.RunTerraformActivityOutput{}, fmt.Errorf("encode plan changes: %w", err)
		}
		//nolint:gosec // UploadLog's sandbox reads it as the sandbox user, as it does the log
		if err := os.WriteFile(changesPath, encoded, 0o644); err != nil {
			return domain.RunTerraformActivityOutput{}, fmt.Errorf("write plan changes: %w", err)
		}
	}
	return domain.RunTerraformActivityOutput{HasChanges: result.HasChanges, Summary: result.Summary}, nil
}

// redactedError is err with every secret masked. A sandbox's error can quote
// what its command printed, such as a show's stderr, and it becomes the run's
// error summary, read by every viewer of the stack; the spool's redaction
// never sees it. An error with nothing to mask keeps its chain.
func redactedError(err error, secrets []string) error {
	text := err.Error()
	for _, secret := range secrets {
		text = strings.ReplaceAll(text, secret, string(redactedMark))
	}
	if text == err.Error() {
		return err
	}
	return errors.New(text)
}

// commandErrorTail is how much of a failed command's spool is searched for its
// error. Terraform prints the error last, so its tail is enough, and a 64 MiB
// log is never read whole.
const commandErrorTail = 1 << 20

// terraformFailure is the error a failed command returns: its own error,
// then closeErr when its log failed to close as well (#337), carrying
// message, what the command printed, as its detail when there is one.
func terraformFailure(runErr, closeErr error, message string) error {
	wrapped := fmt.Errorf("run terraform: %w", runErr)
	if closeErr != nil {
		wrapped = fmt.Errorf("%w; close terraform log: %w", wrapped, closeErr)
	}
	if message == "" {
		return wrapped
	}
	return temporal.NewApplicationErrorWithCause(wrapped.Error(), domain.TerraformCommandFailedErrorType, runErr,
		domain.TerraformCommandFailure{Message: message})
}

// exitedNonZero reports whether err, which crossed the sandbox as text, is
// command's own non-zero exit: the runner's CommandError around os/exec's
// "exit status N".
func exitedNonZero(err error, command domain.TerraformCommandType) bool {
	exited := (&runner.CommandError{Command: command, Err: errors.New("exit status ")}).Error()
	code, ok := strings.CutPrefix(err.Error(), exited)
	_, notCode := strconv.Atoi(code)
	return ok && notCode == nil
}

// printedError is the error a failed command printed, read back from the end
// of its spool at path, from start at the earliest, where the command's own
// output begins: the spool is already redacted, so redaction stays the one
// place a credential is taken out. A read that starts later skips to the
// next line, since what it holds of a cut line is no line's start (#538); it
// reads from one byte earlier, so a window that starts on a line keeps it.
// Anything that stops the read gives "", because a missing message must never
// hide the failure.
func printedError(path string, start int64) string {
	file, err := os.Open(path) //nolint:gosec // the spool this process just wrote, under the run's logs dir
	if err != nil {
		return ""
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return ""
	}
	offset := max(info.Size()-commandErrorTail, start)
	cut := offset > start
	if cut {
		offset--
	}
	tail, err := io.ReadAll(io.NewSectionReader(file, offset, info.Size()-offset))
	if err != nil {
		return ""
	}
	if cut {
		_, tail, _ = bytes.Cut(tail, []byte("\n"))
	}
	return commandError(tail)
}

// changesFileName is the file a plan command's resource changes wait in, in
// the run's logs/ beside the command's log.
func changesFileName(logName string) string {
	return logName + ".changes.json"
}

// UploadLog uploads the log RunTerraform spooled for a command, from a
// sandbox that sees only the spool and the artifact store.
//
// A log with a name the workflow could not have given, or with no spool (its
// command failed before opening one), fails for good: no attempt will find
// it, and retrying would only hold the run back before the log is recorded
// lost.
func (activities *TemplateRunActivities) UploadLog(ctx context.Context, input domain.UploadLogActivityInput) (domain.TemplateRunLog, error) {
	logsDir, err := activities.logsDir(input.TenantID, input.RunID, input.LogName)
	if err != nil {
		return domain.TemplateRunLog{}, temporal.NewNonRetryableApplicationError(err.Error(), "NoLogToUpload", err)
	}
	if _, err := os.Lstat(filepath.Join(logsDir, logsink.FileName(input.LogName))); errors.Is(err, os.ErrNotExist) {
		return domain.TemplateRunLog{}, temporal.NewNonRetryableApplicationError("no log "+input.LogName, "NoLogToUpload", err)
	}
	mounts, groups := activities.storeAccess()
	data, err := activities.sandbox.Run(ctx, sandbox.Job{
		Activity: bodyUploadLog,
		Request: uploadLogRequest{
			Store: activities.store, TenantID: input.TenantID, RunID: input.RunID,
			Name: input.LogName, LogsDir: logsDir, FileName: logsink.FileName(input.LogName),
			ChangesFileName: changesFileName(input.LogName),
		},
		Mounts: append([]sandbox.Mount{{Path: logsDir, ReadOnly: true}}, mounts...),
		Groups: groups,
	}, io.Discard)
	if err != nil {
		return domain.TemplateRunLog{}, fmt.Errorf("upload terraform log: %w", err)
	}
	var log domain.TemplateRunLog
	if err := json.Unmarshal(data, &log); err != nil {
		return domain.TemplateRunLog{}, fmt.Errorf("decode the uploaded log: %w", err)
	}
	return log, nil
}

// UploadPlan encrypts the saved plan and its lock file and stores them for
// the apply phase, from a sandbox that sees the workspace read-only.
func (activities *TemplateRunActivities) UploadPlan(ctx context.Context, input domain.PlanArtifactActivityInput) error {
	return activities.transferPlan(ctx, input, bodyUploadPlan, true)
}

// DownloadPlan puts a run's saved plan and lock file back before init, so
// init installs the providers the plan expects.
func (activities *TemplateRunActivities) DownloadPlan(ctx context.Context, input domain.PlanArtifactActivityInput) error {
	return activities.transferPlan(ctx, input, bodyDownloadPlan, false)
}

func (activities *TemplateRunActivities) transferPlan(ctx context.Context, input domain.PlanArtifactActivityInput, body string, readOnly bool) error {
	var key []byte
	if err := activities.keys.Open(domain.RunKeyID(input.TenantID, input.RunID), input.SealedPlanKey, &key); err != nil {
		return fmt.Errorf("open plan key: %w", err)
	}
	workspace, err := activities.workspaces.Workspace(string(input.TenantID), string(input.RunID))
	if err != nil {
		return err
	}
	if strings.TrimSpace(input.TerraformPath) == "" {
		return errors.New("terraform path is required")
	}
	path, err := within(workspace, input.TerraformPath)
	if err != nil {
		return err
	}
	mounts, groups := activities.storeAccess()
	_, err = activities.sandbox.Run(ctx, sandbox.Job{
		Activity: body,
		Request:  planRequest{Store: activities.store, TenantID: input.TenantID, RunID: input.RunID, TerraformPath: path, PlanKey: key},
		Mounts:   append([]sandbox.Mount{{Path: workspace, ReadOnly: readOnly}}, mounts...),
		Groups:   groups,
	}, io.Discard)
	if readOnly {
		return err
	}
	return activities.workspaces.Explain(string(input.TenantID), string(input.RunID), err)
}

// storeAccess is what a storage sandbox needs beyond its request: on the
// filesystem store, the shared artifacts directory and its group.
func (activities *TemplateRunActivities) storeAccess() ([]sandbox.Mount, []uint32) {
	if activities.store.Kind != config.ArtifactStoreFilesystem {
		return nil, nil
	}
	return []sandbox.Mount{{Path: activities.store.FilesystemRoot}}, []uint32{artifactsGroup}
}

// logsDir is the run's logs directory, once logName is checked to be a name
// the workflow could have given a log: it becomes a file name there.
func (activities *TemplateRunActivities) logsDir(tenant domain.TenantID, run domain.TemplateRunID, logName string) (string, error) {
	if !domain.ValidLogName(logName) {
		return "", fmt.Errorf("invalid log name %q", logName)
	}
	return activities.workspaces.LogsDir(string(tenant), string(run))
}

// within returns path, cleaned, if it is the workspace or inside it. Paths in
// activity inputs come from the workflow; checked here, a body is never
// pointed at a path its sandbox should not use.
func within(workspace, path string) (string, error) {
	clean := filepath.Clean(path)
	rel, err := filepath.Rel(workspace, clean)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%q is outside the run's workspace", path)
	}
	return clean, nil
}

// ReleaseRunKey drops a finished run's sealing key, so nothing sealed to it can
// be opened afterwards.
func (activities *TemplateRunActivities) ReleaseRunKey(_ context.Context, input domain.ReleaseRunKeyActivityInput) error {
	activities.keys.Forget(domain.RunKeyID(input.TenantID, input.RunID))
	return nil
}

// recordActivityHeartbeat reports to Temporal when there is an activity to
// report to. RunTerraform is exercised directly by tests holding an ordinary
// context, where recording a heartbeat would panic.
//
// The heartbeat carries no details. Temporal does not read them: what keeps an
// activity alive is that a heartbeat arrived, not what it said, and the
// timeout behaves identically whether the payload describes the command's
// progress or is empty. Progress reporting is worth adding back the day
// someone needs to diagnose a stalled run from the Temporal UI, and it would
// have to carry what the command has produced and how long it has been quiet,
// since neither is derivable from the heartbeat timestamps Temporal keeps on
// its own. Nothing reads it today, so nothing is sent.
func recordActivityHeartbeat(ctx context.Context) {
	if !activity.IsActivity(ctx) {
		return
	}
	activity.RecordHeartbeat(ctx)
}

// startHeartbeat reports liveness to Temporal until the returned stop function
// is called.
//
// The ticker is what keeps a long apply alive: Temporal fails an activity that
// misses its heartbeat timeout, so a command that runs for the better part of
// an hour has to say so on its own, and only the executor knows it is still
// there. Stopping is synchronous -- the goroutine has ended before stop
// returns -- so no heartbeat is recorded after the activity has returned.
func (activities *TemplateRunActivities) startHeartbeat(ctx context.Context) (stop func()) {
	heartbeat := activities.heartbeat
	if heartbeat == nil {
		heartbeat = recordActivityHeartbeat
	}
	interval := activities.heartbeatInterval
	if interval <= 0 {
		interval = domain.TerraformHeartbeatInterval
	}

	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				heartbeat(ctx)
			}
		}
	}()

	return func() {
		close(done)
		<-stopped
	}
}

// redactingWriter replaces credential values in command output before it
// reaches the log. Output arrives in chunks cut anywhere (pipe reads, the
// sandbox's 32 KiB frames), so a value can straddle two writes and be whole
// in neither: the writer holds back the end of the output while a value may
// still be running through it, until a later write or Close settles it (#696).
type redactingWriter struct {
	writer  io.WriteCloser
	secrets [][]byte
	// held is raw output not yet redacted: what a value may still be running
	// through. It is redacted when it is let go, with whatever follows it.
	held []byte
	// maxHeld bounds held. A value runs through at most its own length, plus
	// one whole value the cut moved back over, so only a value whose text
	// overlaps itself (aa, abab), printed over and over, can chain past it.
	maxHeld int
}

// newRedactingWriter wraps a log destination and replaces exact credential
// values, longest first as redactedValues orders them.
func newRedactingWriter(writer io.WriteCloser, secrets []string) *redactingWriter {
	values := make([][]byte, len(secrets))
	longest := 0
	for i, secret := range secrets {
		values[i] = []byte(secret)
		longest = max(longest, len(secret))
	}
	return &redactingWriter{writer: writer, secrets: values, maxHeld: 4 * longest}
}

var redactedMark = []byte("******")

// Write redacts configured secrets before forwarding command output to the
// destination, keeping back only what a value may still be running through.
// It reports len(body): the stream wrote all of it, whatever is held.
func (writer *redactingWriter) Write(body []byte) (int, error) {
	output := slices.Concat(writer.held, body)
	release := writer.settled(output)
	if release > 0 {
		if _, err := writer.writer.Write(writer.redact(output[:release])); err != nil {
			return 0, err
		}
	}
	writer.held = slices.Clone(output[release:])
	return len(body), nil
}

// settled is how much of output can be redacted and let go now. It is decided
// on the raw bytes, before any replacement: replacing a value inside a longer
// one first would hide the longer one's start and let the rest of it out.
// Nothing let go may end inside a value, finished or not: the cut starts
// before any end of output that a value starts with, then moves back past any
// whole value it would split.
func (writer *redactingWriter) settled(output []byte) int {
	cut := len(output) - writer.unfinishedValue(output)
	for moved := true; moved && cut > 0; {
		moved = false
		for _, secret := range writer.secrets {
			if start, ok := spanning(output, secret, cut); ok {
				cut, moved = start, true
			}
		}
	}
	// Past the bound, a chain of one self-overlapping value is let go
	// redacted, but an unfinished value at the end is still held. Without the
	// bound every write would walk the whole chain again.
	if len(output)-cut > writer.maxHeld {
		return len(output) - writer.unfinishedValue(output)
	}
	return cut
}

// spanning finds an occurrence of secret in output that starts before cut
// and ends after it.
func spanning(output []byte, secret []byte, cut int) (int, bool) {
	from := max(cut-len(secret)+1, 0)
	to := min(cut+len(secret)-1, len(output))
	if to-from < len(secret) {
		return 0, false
	}
	index := bytes.Index(output[from:to], secret)
	if index < 0 {
		return 0, false
	}
	return from + index, true
}

// unfinishedValue is the length of the longest end of output that some value
// starts with but doesn't finish: the part a later write may complete.
func (writer *redactingWriter) unfinishedValue(output []byte) int {
	longest := 0
	for _, secret := range writer.secrets {
		for start := max(len(output)-len(secret)+1, 0); len(output)-start > longest; start++ {
			if bytes.HasPrefix(secret, output[start:]) {
				longest = len(output) - start
				break
			}
		}
	}
	return longest
}

// redact replaces every whole value in output, longest first.
func (writer *redactingWriter) redact(output []byte) []byte {
	redacted := slices.Clone(output)
	for _, secret := range writer.secrets {
		redacted = bytes.ReplaceAll(redacted, secret, redactedMark)
	}
	return redacted
}

// Close writes what was held back, redacted, and releases the wrapped log
// destination. An unfinished value at the very end goes out as the command
// wrote it: it was never whole, and text that merely starts like a value must
// not be masked.
func (writer *redactingWriter) Close() error {
	var flushErr error
	if len(writer.held) > 0 {
		_, flushErr = writer.writer.Write(writer.redact(writer.held))
		writer.held = nil
	}
	return errors.Join(flushErr, writer.writer.Close())
}

// redactedValues lists the values to scrub from Terraform logs, longest first
// so a value that contains another is replaced whole: every non-empty value
// except those whose name is marked plain.
func redactedValues(credentials domain.RunCredentials) []string {
	secrets := make([]string, 0, len(credentials.Environment))
	for name, value := range credentials.Environment {
		if value != "" && !slices.Contains(credentials.Plain, name) && !slices.Contains(secrets, value) {
			secrets = append(secrets, value)
		}
	}
	// The workload identity token is never plain: until it expires it is the
	// role it was minted for.
	if token := credentials.IdentityToken; token != nil && token.Value != "" && !slices.Contains(secrets, token.Value) {
		secrets = append(secrets, token.Value)
	}
	// Ties break by value, so overlapping values of one length are replaced
	// in the same order on every run.
	sort.Slice(secrets, func(i, j int) bool {
		if len(secrets[i]) != len(secrets[j]) {
			return len(secrets[i]) > len(secrets[j])
		}
		return secrets[i] < secrets[j]
	})
	return secrets
}

// resolveCredentialEnvironment decrypts inherited Stack credentials and applies
// StackTemplate overrides. The entry that wins a name decides whether that
// name is plain, so an override changes sensitivity along with the value.
//
// Each scope's AWS connection lies beneath that scope's own entries, so the
// layers are, lowest first: the stack's connection, the stack's entries, the
// template's connection, the template's entries. Anything set by hand in an
// Environment wins over a connection, as a static key does (owner,
// 2026-12-08).
func resolveCredentialEnvironment(ctx context.Context, reader CredentialReader, decryptor CredentialDecryptor, tenantID domain.TenantID, stackTemplateID domain.StackTemplateID) (domain.RunCredentials, error) {
	credentials, err := reader.ListCredentialsForStackTemplate(ctx, tenantID, stackTemplateID)
	if err != nil {
		return domain.RunCredentials{}, err
	}
	stackConnection, templateConnection, err := reader.ConnectedAWSConnectionsForStackTemplate(ctx, tenantID, stackTemplateID)
	if err != nil {
		return domain.RunCredentials{}, fmt.Errorf("read aws connections: %w", err)
	}
	layers := newRunEnvironment()
	for _, scope := range []struct {
		connection   *domain.AWSConnection
		fromTemplate bool
	}{{stackConnection, false}, {templateConnection, true}} {
		if scope.connection != nil {
			layers.connect(*scope.connection)
		}
		for _, credential := range credentials {
			if (credential.StackTemplateID != "") != scope.fromTemplate {
				continue
			}
			value, err := decryptor.Decrypt(credential.Ciphertext)
			if err != nil {
				return domain.RunCredentials{}, fmt.Errorf("decrypt %q: %w", credential.Name, err)
			}
			layers.set(credential.Name, value, credential.Sensitive)
		}
	}
	return layers.credentials(), nil
}

// runEnvironment is a run's Environment as its layers are laid on, lowest
// first: what each name holds, whether that value is sensitive, and whether
// an AWS connection put it there.
type runEnvironment struct {
	values         map[string]string
	sensitive      map[string]bool
	fromConnection map[string]bool
}

func newRunEnvironment() runEnvironment {
	return runEnvironment{values: map[string]string{}, sensitive: map[string]bool{}, fromConnection: map[string]bool{}}
}

// connect lays a connection's settings on. Role ARNs are no secret, and an
// AWS error naming the role is useless with it redacted, so they are plain.
func (layers runEnvironment) connect(connection domain.AWSConnection) {
	for name, value := range workloadidentity.ConnectionEnvironment(connection) {
		layers.values[name], layers.sensitive[name], layers.fromConnection[name] = value, false, true
	}
}

// set lays one entry set by hand on. A hand-set run role is one role for
// both phases, so it also clears the phase roles a connection beneath it
// brought, which AWSRoleFor would otherwise prefer.
func (layers runEnvironment) set(name, value string, sensitive bool) {
	layers.values[name], layers.sensitive[name], layers.fromConnection[name] = value, sensitive, false
	if name != workloadidentity.AWSRunRoleVariable {
		return
	}
	for _, phaseRole := range []string{workloadidentity.AWSPlanRoleVariable, workloadidentity.AWSApplyRoleVariable} {
		if layers.fromConnection[phaseRole] {
			delete(layers.values, phaseRole)
			delete(layers.sensitive, phaseRole)
		}
	}
}

func (layers runEnvironment) credentials() domain.RunCredentials {
	var plain []string
	for name, isSensitive := range layers.sensitive {
		if !isSensitive {
			plain = append(plain, name)
		}
	}
	slices.Sort(plain)
	return domain.RunCredentials{Environment: layers.values, Plain: plain}
}

func terraformPath(input domain.RunTerraformActivityInput) string {
	if strings.TrimSpace(input.TerraformPath) != "" {
		return input.TerraformPath
	}
	return input.WorkspacePath
}
