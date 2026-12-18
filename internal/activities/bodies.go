package activities

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/vishu42/openplan/internal/artifacts"
	"github.com/vishu42/openplan/internal/config"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/planbundle"
	"github.com/vishu42/openplan/internal/runner"
	"github.com/vishu42/openplan/internal/sandbox"
)

// The bodies a sandbox runs: openplan-executor activity <name>.
const (
	bodyFetchSource  = "fetch-source"
	bodyRunTerraform = "run-terraform"
	bodyUploadLog    = "upload-log"
	bodyUploadPlan   = "upload-plan"
	bodyDownloadPlan = "download-plan"
)

type fetchSourceRequest struct {
	RepoURL       string
	CommitSHA     string
	Ref           string
	SourcePath    string
	TerraformPath string
	// Token is scoped to this repository, read-only: what it reaches, the
	// sandbox's tofu gets anyway.
	Token string
}

// runTerraformRequest carries the run's cloud credentials and nothing else
// secret: the sandbox it goes to runs tenant code.
type runTerraformRequest struct {
	TerraformPath string
	WorkspaceName string
	Command       domain.TerraformCommandType
	// omitempty: a nil config would otherwise cross as null, which the runner
	// refuses as not an object, where nil means no variables.
	ConfigJSON json.RawMessage `json:",omitempty"`
	// RunCredentials are the command's Environment, the names in it that are
	// plain, and its workload identity token. Embedded, they cross as fields
	// of the request.
	domain.RunCredentials
}

type runTerraformResult struct {
	HasChanges bool
	Summary    domain.PlanSummary
	// Changes is a plan's resource changes, masked inside the sandbox. It
	// travels in the result frame, which holds 1 MiB, so the parser cuts it
	// to domain.MaxPlanChangesBytes.
	Changes *domain.PlanChanges `json:",omitempty"`
}

// uploadLogRequest carries storage access: its sandbox runs only our code.
type uploadLogRequest struct {
	Store    config.ArtifactStoreConfig
	TenantID domain.TenantID
	RunID    domain.TemplateRunID
	Name     string
	LogsDir  string
	FileName string
	// ChangesFileName is the plan's resource changes RunTerraform wrote
	// beside the log, uploaded with it when it is there. Only a plan command
	// writes one.
	ChangesFileName string `json:",omitempty"`
}

// planRequest carries storage access and the plan key: its sandbox runs only
// our code.
type planRequest struct {
	Store         config.ArtifactStoreConfig
	TenantID      domain.TenantID
	RunID         domain.TemplateRunID
	TerraformPath string
	PlanKey       []byte
}

// Bodies are the activities' bodies, the part that runs inside a sandbox.
type Bodies struct {
	terraform *runner.LocalTerraformRunner
	git       *runner.LocalGitRunner
	// logs, plans and changes, when set, stand in for the stores a request
	// names. Tests set them; in a sandbox they stay nil.
	logs    TemplateRunLogStore
	plans   PlanArtifactStore
	changes PlanChangesStore
}

// NewBodies returns the bodies as a sandbox runs them: git and tofu as plain
// children, the stores the requests name.
func NewBodies() *Bodies {
	executor := runner.ProcessExecutor{}
	return &Bodies{
		terraform: runner.NewLocalTerraformRunnerWithExecutor(executor),
		git:       runner.NewLocalGitRunnerWithExecutor(executor),
	}
}

// Handlers maps each body's name to it.
func (b *Bodies) Handlers() map[string]sandbox.Handler {
	return map[string]sandbox.Handler{
		bodyFetchSource:  handle(b.fetchSource),
		bodyRunTerraform: handle(b.runTerraform),
		bodyUploadLog:    handle(b.uploadLog),
		bodyUploadPlan:   handle(b.uploadPlan),
		bodyDownloadPlan: handle(b.downloadPlan),
	}
}

// handle adapts a typed body to a sandbox.Handler.
func handle[Request any, Result any](body func(context.Context, Request, io.Writer) (Result, error)) sandbox.Handler {
	return func(ctx context.Context, raw json.RawMessage, output io.Writer) (any, error) {
		var request Request
		if err := json.Unmarshal(raw, &request); err != nil {
			return nil, fmt.Errorf("decode the request: %w", err)
		}
		return body(ctx, request, output)
	}
}

func (b *Bodies) fetchSource(ctx context.Context, request fetchSourceRequest, _ io.Writer) (struct{}, error) {
	credential := runner.NewGitCredential(request.Token)
	if request.CommitSHA != "" {
		if err := b.git.CheckoutCommit(ctx, request.RepoURL, request.CommitSHA, request.SourcePath, credential); err != nil {
			return struct{}{}, fmt.Errorf("checkout source commit %s: %w", request.CommitSHA, err)
		}
	} else if err := b.git.Clone(ctx, request.RepoURL, request.Ref, request.SourcePath, credential); err != nil {
		return struct{}{}, fmt.Errorf("clone source: %w", err)
	}
	if err := checkSourceRoot(request.SourcePath, request.TerraformPath); err != nil {
		return struct{}{}, fmt.Errorf("source root: %w", err)
	}
	return struct{}{}, nil
}

// checkSourceRoot holds the run's template root to the rule sync held it to,
// inside the clone. A run checks out the commit sync validated, but the
// template is untrusted, so the run checks again rather than trust that.
func checkSourceRoot(sourcePath, terraformPath string) error {
	rootPath, err := filepath.Rel(sourcePath, terraformPath)
	if err != nil {
		return err
	}
	repo, err := os.OpenRoot(sourcePath)
	if errors.Is(err, fs.ErrNotExist) {
		return errors.New("directory does not exist")
	}
	if err != nil {
		return err
	}
	defer repo.Close()
	return checkTemplateRoot(repo, rootPath)
}

func (b *Bodies) runTerraform(ctx context.Context, request runTerraformRequest, output io.Writer) (runTerraformResult, error) {
	result, err := b.terraform.Run(ctx, runner.TerraformCommand{
		WorkspacePath: request.TerraformPath,
		WorkspaceName: request.WorkspaceName,
		Command:       request.Command,
		ConfigJSON:    request.ConfigJSON,
		Environment:   request.Environment,
		IdentityToken: request.IdentityToken,
		// The change list leaves the sandbox, read by every viewer of the
		// stack, so it masks the same values the run's log does (#920).
		Secrets: redactedValues(request.RunCredentials),
		Stdout:  output,
		Stderr:  output,
	})
	return runTerraformResult{HasChanges: result.HasChanges, Summary: result.Summary, Changes: result.Changes}, err
}

func (b *Bodies) uploadLog(ctx context.Context, request uploadLogRequest, _ io.Writer) (domain.TemplateRunLog, error) {
	stores, err := b.stores(request.Store)
	if err != nil {
		return domain.TemplateRunLog{}, err
	}
	names := []string{request.FileName}
	if request.ChangesFileName != "" {
		names = append(names, request.ChangesFileName)
	}
	files, err := sandbox.ReadFiles(request.LogsDir, names)
	if err != nil {
		return domain.TemplateRunLog{}, err
	}
	content, ok := files[request.FileName]
	if !ok {
		return domain.TemplateRunLog{}, fmt.Errorf("no log %s", request.FileName)
	}
	// Best effort: the plan log is the record of every change, so failing to
	// store the list must not lose the log with it. FinishPlan finds no list
	// and records it as unavailable, pointing the reviewer at this log.
	if changes, ok := files[request.ChangesFileName]; ok && request.ChangesFileName != "" && stores.changes != nil {
		_ = stores.changes.PutPlanChanges(ctx, request.TenantID, request.RunID, changes)
	}
	return stores.logs.PutTemplateRunLog(ctx, request.TenantID, request.RunID, request.Name, bytes.NewReader(content))
}

func (b *Bodies) uploadPlan(ctx context.Context, request planRequest, _ io.Writer) (struct{}, error) {
	stores, err := b.stores(request.Store)
	if err != nil {
		return struct{}{}, err
	}
	plans := stores.plans
	files, err := sandbox.ReadFiles(request.TerraformPath, planbundle.Files)
	if err != nil {
		return struct{}{}, fmt.Errorf("read saved plan: %w", err)
	}
	bundle, err := planbundle.Pack(files)
	if err != nil {
		return struct{}{}, fmt.Errorf("pack saved plan: %w", err)
	}
	sealed, err := planbundle.Seal(request.PlanKey, bundle, domain.RunKeyID(request.TenantID, request.RunID))
	if err != nil {
		return struct{}{}, fmt.Errorf("seal saved plan: %w", err)
	}
	return struct{}{}, plans.PutPlan(ctx, request.TenantID, request.RunID, sealed)
}

func (b *Bodies) downloadPlan(ctx context.Context, request planRequest, _ io.Writer) (struct{}, error) {
	stores, err := b.stores(request.Store)
	if err != nil {
		return struct{}{}, err
	}
	plans := stores.plans
	sealed, err := plans.GetPlan(ctx, request.TenantID, request.RunID)
	if err != nil {
		return struct{}{}, err
	}
	bundle, err := planbundle.Open(request.PlanKey, sealed, domain.RunKeyID(request.TenantID, request.RunID))
	if err != nil {
		return struct{}{}, err
	}
	files, err := planbundle.Unpack(bundle)
	if err != nil {
		return struct{}{}, err
	}
	if err := sandbox.WriteFiles(request.TerraformPath, files); err != nil {
		return struct{}{}, fmt.Errorf("write saved plan: %w", err)
	}
	return struct{}{}, nil
}

// bodyStores are the artifact stores a storage body writes to.
type bodyStores struct {
	logs    TemplateRunLogStore
	plans   PlanArtifactStore
	changes PlanChangesStore
}

// stores opens the stores cfg names, unless a test set its own; then only
// those are used, and the rest stay nil for the bodies to skip.
func (b *Bodies) stores(cfg config.ArtifactStoreConfig) (bodyStores, error) {
	if b.logs != nil || b.plans != nil || b.changes != nil {
		return bodyStores{logs: b.logs, plans: b.plans, changes: b.changes}, nil
	}
	stores, err := openStores(cfg)
	if err != nil {
		return bodyStores{}, fmt.Errorf("open the artifact store: %w", err)
	}
	return stores, nil
}

// openStores opens the artifact store cfg names, under each store the bodies
// and the executor write through.
func openStores(cfg config.ArtifactStoreConfig) (bodyStores, error) {
	store, err := artifacts.NewObjectStore(cfg)
	if err != nil {
		return bodyStores{}, err
	}
	return bodyStores{
		logs:    artifacts.NewLogStore(store),
		plans:   artifacts.NewPlanStore(store),
		changes: artifacts.NewPlanChangesStore(store),
	}, nil
}

// OpenPlanStore opens the plan store cfg names: the executor's, which
// CleanupWorkspace deletes applied plans from.
func OpenPlanStore(cfg config.ArtifactStoreConfig) (PlanArtifactStore, error) {
	stores, err := openStores(cfg)
	if err != nil {
		return nil, err
	}
	return stores.plans, nil
}
