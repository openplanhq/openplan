package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"reflect"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"github.com/vishu42/openplan/internal/activities"
	"github.com/vishu42/openplan/internal/api"
	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/artifacts"
	"github.com/vishu42/openplan/internal/authentication"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/bootstrap"
	"github.com/vishu42/openplan/internal/config"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/encryption"
	"github.com/vishu42/openplan/internal/githubapp"
	"github.com/vishu42/openplan/internal/githubrepo"
	"github.com/vishu42/openplan/internal/logging"
	"github.com/vishu42/openplan/internal/logsink"
	"github.com/vishu42/openplan/internal/postgres"
	"github.com/vishu42/openplan/internal/queue"
	"github.com/vishu42/openplan/internal/runner"
	"github.com/vishu42/openplan/internal/temporal"
	"github.com/vishu42/openplan/internal/version"
	"github.com/vishu42/openplan/internal/workflows"
	"github.com/vishu42/openplan/internal/workloadidentity"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	temporalworker "go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// The API's log reader is an artifacts.LogStore, and runWithDependencies
// reads plan changes through it by type assertion; this keeps the assertion
// from silently failing if LogStore stops serving them.
var _ activities.PlanChangesReader = artifacts.LogStore{}

type postgresPool interface {
	Ping(context.Context) error
	Close()
}

type appRepositories interface {
	// EnsureWorkloadIdentityKeys is the install's workload identity signing
	// keys, made on first use.
	EnsureWorkloadIdentityKeys(ctx context.Context, generate func() (string, error)) ([]string, error)
	app.StackRepository
	app.StackOverviewRepository
	app.StackTemplateRepository
	app.StackTemplateInstaller
	app.AWSConnectionRepository
	app.TemplateRunRepository
	app.TemplateRevisionMetadataRepository
	app.TemplateRevisionRepository
	app.TemplateRepository
	app.TemplateRunLogRepository
	app.AuditRepository
	app.UserRepository
	app.UnitOfWork
	queue.Reader
}

// controlStore is what the control plane needs from the store beyond serving
// HTTP: the queue loop claims and settles intents, and the control activities
// write run and sync state.
type controlStore interface {
	queue.Backend
	queue.Enqueuer
	activities.ControlStore
	activities.TemplateSyncStore
}

type temporalWorker interface {
	RegisterWorkflowWithOptions(any, workflow.RegisterOptions)
	RegisterActivityWithOptions(any, activity.RegisterOptions)
	Start() error
	Stop()
}

type queueController interface {
	Run(context.Context)
}

type tokenVerifier interface {
	authentication.Verifier
	authentication.EndpointSource
	VerifyLogoutToken(context.Context, string) (authentication.LogoutToken, error)
	Close(context.Context) error
}

type apiDependencies struct {
	newPostgresPool      func(context.Context, string) (postgresPool, error)
	migratePostgres      func(context.Context, postgresPool) error
	migrateAuthorization func(context.Context, string) error
	newStore             func(postgresPool, *queue.SpecRegistry, *encryption.Cipher, *encryption.Cipher) (appRepositories, error)
	newLogReader         func(config.ArtifactStoreConfig) (app.TemplateRunLogReader, error)
	newService           func(app.Service) *app.Service
	newVerifier          func(context.Context, authentication.OIDCVerifierConfig) (tokenVerifier, error)
	newAuthorization     func(context.Context, postgresPool, string) (*authorization.Authorization, error)
	// listen binds an address the api serves on: the public one and, when
	// configured, the metrics listener's.
	listen func(context.Context, string) (net.Listener, error)
	// dialLiveLogs connects to the Valkey the executor publishes commands'
	// output to: the API ends each finished log's stream there.
	dialLiveLogs func(ctx context.Context, url string) (*redis.Client, error)
	// dialLiveLogReaders connects the client the live log registry reads
	// with, kept apart from dialLiveLogs' so tailers' blocking reads cannot
	// starve the writes that end each stream.
	dialLiveLogReaders func(ctx context.Context, url string) (*redis.Client, error)
	// newLiveLogSubscriber builds what the events route follows logs with.
	newLiveLogSubscriber func(logsink.Reader) api.LiveLogSubscriber

	dialTemporal       func(context.Context, temporal.Config) (client.Client, error)
	newWorker          func(client.Client, string, temporalworker.Options) temporalWorker
	newDispatcher      func(client.Client, temporal.DispatcherOptions) app.WorkflowDispatcher
	newQueueController func(controlStore, app.WorkflowDispatcher) (queueController, error)
	// registerControl attaches every workflow and control activity to the
	// worker polling the control queue.
	registerControl func(temporalWorker, controlStore, githubrepo.TokenSource, logsink.Stream, activities.PlanChangesReader, *workloadidentity.Issuer, templatePoller)
}

// optionalPort narrows the wired store to a port it may not implement, nil
// when it doesn't: the service checks for a nil port before it uses one.
func optionalPort[Port any](store appRepositories) Port {
	port, _ := store.(Port)
	return port
}

// requiredPort narrows the wired store to a port the API can't run without.
// A swallowed assertion failure would boot the API clean and surface only at
// first use (a login callback, the first control-queue run) as a nil-pointer
// panic, instead of a startup error naming the actual defect.
func requiredPort[Port any](store appRepositories) (Port, error) {
	port, ok := store.(Port)
	if !ok {
		return port, fmt.Errorf("store %T does not implement %s", store, reflect.TypeFor[Port]())
	}
	return port, nil
}

func main() {
	// A template's reader: this binary, started by the api for one sync. It is
	// not the api and must not run its startup.
	if len(os.Args) > 1 && os.Args[1] == activities.ReadTemplateSubcommand {
		os.Exit(activities.ServeReadTemplate(os.Args[2:], os.Stdout, os.Stderr))
	}
	// First, so every line the process writes is in the one format, the
	// failure to start included.
	slog.SetDefault(newLogger(os.Stderr, os.Getenv))
	ctx, stop := shutdownContext()
	if words := os.Args[1:]; len(words) > 0 {
		code := runWords(ctx, words, os.Getenv, os.Stdout, os.Stderr, openAdminsOnPostgres)
		stop()
		os.Exit(code)
	}
	err := run(ctx, os.Getenv, version.Read(version.ImagePath))
	stop()
	if err != nil {
		slog.Error("openplan API failed", "error", err)
		os.Exit(1)
	}
}

// newLogger is the api's logger, writing to w as getenv's OPENPLAN_ENVIRONMENT
// and OPENPLAN_DEBUG say (docs/operations.md, "Logs").
func newLogger(w io.Writer, getenv func(string) string) *slog.Logger {
	return logging.New(w, config.LoadLogOptions(getenv))
}

// shutdownContext returns a context canceled on SIGINT or SIGTERM.
//
// The API is not only an HTTP server: since the control plane moved here it
// also runs the Temporal worker on the control queue and the queue loop. Both
// stop by way of the context this returns -- serve shuts each server down on
// it, and run's deferred stopControlPlane drains the worker. Handing
// run a context.Background() instead means the process dies on SIGTERM with
// the worker still registered, abandoning in-flight control activities until
// Temporal times them out.
//
// cmd/executor gets the same behavior from worker.Run(InterruptCh()), which is
// what cmd/worker used before the split.
func shutdownContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
}

// concretePool unwraps the pool the defaults were built with: migrations, the
// store and the embedded OpenFGA server each need pgx's own type.
func concretePool(pool postgresPool) (*pgxpool.Pool, error) {
	concrete, ok := pool.(*pgxpool.Pool)
	if !ok {
		return nil, fmt.Errorf("unexpected postgres pool type %T", pool)
	}
	return concrete, nil
}

func defaultAPIDependencies() apiDependencies {
	return apiDependencies{
		newPostgresPool: func(ctx context.Context, databaseURL string) (postgresPool, error) {
			return postgres.NewPool(ctx, databaseURL)
		},
		migratePostgres: func(ctx context.Context, pool postgresPool) error {
			pgxPool, err := concretePool(pool)
			if err != nil {
				return err
			}
			return postgres.Migrate(ctx, pgxPool)
		},
		migrateAuthorization: authorization.Migrate,
		newStore: func(pool postgresPool, specs *queue.SpecRegistry, credentialCipher *encryption.Cipher, sessionCipher *encryption.Cipher) (appRepositories, error) {
			pgxPool, err := concretePool(pool)
			if err != nil {
				return nil, err
			}
			return postgres.NewStore(pgxPool,
				postgres.WithQueueSpecs(specs),
				postgres.WithCredentialCipher(credentialCipher),
				postgres.WithSessionCipher(sessionCipher),
			), nil
		},
		newLogReader: func(cfg config.ArtifactStoreConfig) (app.TemplateRunLogReader, error) {
			store, err := artifacts.NewObjectStore(cfg)
			if err != nil {
				return nil, err
			}
			return artifacts.NewLogStore(store), nil
		},
		newService: app.NewService,
		newVerifier: func(ctx context.Context, cfg authentication.OIDCVerifierConfig) (tokenVerifier, error) {
			return authentication.NewOIDCVerifier(ctx, cfg)
		},
		newAuthorization: func(ctx context.Context, pool postgresPool, storeName string) (*authorization.Authorization, error) {
			// The embedded server needs the concrete pool: its writes join the
			// transactions the repositories open on that same pool, which is
			// the whole reason it is embedded rather than dialled.
			concrete, err := concretePool(pool)
			if err != nil {
				return nil, err
			}
			return authorization.New(ctx, concrete, storeName)
		},
		listen:             listen,
		dialLiveLogs:       logsink.Dial,
		dialLiveLogReaders: logsink.DialReaders,
		newLiveLogSubscriber: func(reader logsink.Reader) api.LiveLogSubscriber {
			return logsink.NewRegistry(reader)
		},
		dialTemporal: temporal.Dial,
		newWorker: func(temporalClient client.Client, taskQueue string, options temporalworker.Options) temporalWorker {
			return temporalworker.New(temporalClient, taskQueue, options)
		},
		newDispatcher: func(temporalClient client.Client, options temporal.DispatcherOptions) app.WorkflowDispatcher {
			return temporal.NewDispatcher(temporalClient, options)
		},
		newQueueController: func(store controlStore, dispatcher app.WorkflowDispatcher) (queueController, error) {
			registry, err := app.NewQueueRegistry(dispatcher)
			if err != nil {
				return nil, err
			}
			return queue.NewController(store, registry, store, queue.Options{}), nil
		},
		registerControl: registerControl,
	}
}

// templatePoller syncs the templates whose branch moved; *app.Service is one.
type templatePoller interface {
	SyncMovedTemplates(context.Context, app.BranchHeads) error
}

// identity is nil on an install with no workload identity issuer.
func registerControl(worker temporalWorker, store controlStore, gitHubTokens githubrepo.TokenSource, live logsink.Stream, planChanges activities.PlanChangesReader, identity *workloadidentity.Issuer, poller templatePoller) {
	for _, registration := range workflows.Registered() {
		worker.RegisterWorkflowWithOptions(registration.Workflow, workflow.RegisterOptions{
			Name: registration.Name,
		})
	}

	control := activities.NewControlActivities(store, gitHubTokens, live).WithPlanChanges(planChanges).WithWorkloadIdentity(identity)
	worker.RegisterActivityWithOptions(control.RecordTemplateRunStatus, activity.RegisterOptions{
		Name: domain.RecordTemplateRunStatusActivityName,
	})
	worker.RegisterActivityWithOptions(control.RecordTemplateRunStep, activity.RegisterOptions{
		Name: domain.RecordTemplateRunStepActivityName,
	})
	worker.RegisterActivityWithOptions(control.RecordTemplateRunEvent, activity.RegisterOptions{
		Name: domain.RecordTemplateRunEventActivityName,
	})
	worker.RegisterActivityWithOptions(control.RecordTemplateRunLog, activity.RegisterOptions{
		Name: domain.RecordTemplateRunLogActivityName,
	})
	worker.RegisterActivityWithOptions(control.SealRunCredentials, activity.RegisterOptions{
		Name: domain.SealRunCredentialsActivityName,
	})
	worker.RegisterActivityWithOptions(control.SealSourceToken, activity.RegisterOptions{
		Name: domain.SealSourceTokenActivityName,
	})
	worker.RegisterActivityWithOptions(control.SealPlanKey, activity.RegisterOptions{
		Name: domain.SealPlanKeyActivityName,
	})
	worker.RegisterActivityWithOptions(control.FinishPlan, activity.RegisterOptions{
		Name: domain.FinishPlanActivityName,
	})
	worker.RegisterActivityWithOptions(control.BeginApply, activity.RegisterOptions{
		Name: domain.BeginApplyActivityName,
	})
	worker.RegisterActivityWithOptions(control.RecordAutoApprovedPlan, activity.RegisterOptions{
		Name: domain.RecordAutoApprovedPlanActivityName,
	})

	sync := activities.NewTemplateSyncActivities(store, activities.WithTemplateSyncTokenSource(gitHubTokens))
	worker.RegisterActivityWithOptions(sync.RecordTemplateSyncStatus, activity.RegisterOptions{
		Name: domain.RecordTemplateSyncStatusActivityName,
	})
	worker.RegisterActivityWithOptions(sync.RecordTemplateSyncStep, activity.RegisterOptions{
		Name: domain.RecordTemplateSyncStepActivityName,
	})
	worker.RegisterActivityWithOptions(sync.SyncTemplate, activity.RegisterOptions{
		Name: domain.SyncTemplateActivityName,
	})

	// The poll asks GitHub with the same tokens the sync clones with.
	repos := githubrepo.Repos{Git: runner.NewLocalGitRunner(), Tokens: gitHubTokens}
	worker.RegisterActivityWithOptions(activities.Heartbeating(func(ctx context.Context) error {
		return poller.SyncMovedTemplates(ctx, repos)
	}), activity.RegisterOptions{
		Name: domain.SyncMovedTemplatesActivityName,
	})
}

func run(ctx context.Context, getenv func(string) string, ownVersion string) error {
	// Before anything that can fail, so a start that fails has said which
	// version it was.
	slog.InfoContext(ctx, "openplan API starting", "version", ownVersion)
	return runWithDependencies(ctx, getenv, ownVersion, defaultAPIDependencies())
}

func runWithDependencies(ctx context.Context, getenv func(string) string, ownVersion string, deps apiDependencies) error {
	cfg, err := config.LoadAPIConfig(getenv)
	if err != nil {
		return fmt.Errorf("load api config: %w", err)
	}

	sessionSealer, err := encryption.NewCipher(cfg.Security.SessionEncryptionKey.Value())
	if err != nil {
		return fmt.Errorf("create session sealer: %w", err)
	}
	publicURL := strings.TrimRight(cfg.Security.PublicURL.String(), "/")

	// Constructing the verifier fetches the provider's discovery document, so
	// an unreachable issuer is a boot failure rather than a first-login one.
	verifier, err := deps.newVerifier(ctx, authentication.OIDCVerifierConfig{
		IssuerURL: cfg.Security.OIDC.IssuerURL,
		Audience:  cfg.Security.OIDC.ClientID,
	})
	if err != nil {
		return fmt.Errorf("create token verifier: %w", err)
	}
	defer verifier.Close(context.WithoutCancel(ctx))

	flow, err := authentication.NewFlow(authentication.FlowConfig{
		ClientID:     cfg.Security.OIDC.ClientID,
		ClientSecret: cfg.Security.OIDC.ClientSecret.Value(),
		RedirectURI:  publicURL + "/v1/auth/callback",
		Endpoints:    verifier,
		HTTPClient:   &http.Client{Timeout: 10 * time.Second},
	})
	if err != nil {
		return fmt.Errorf("create oidc flow: %w", err)
	}

	pool, err := deps.newPostgresPool(ctx, cfg.PostgresURL)
	if err != nil {
		return fmt.Errorf("create postgres pool: %w", err)
	}
	defer pool.Close()

	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping postgres: %w", err)
	}

	// As soon as there is a pool to report on, so the migrations' connections
	// count too, and a metrics port that is taken stops the start here rather
	// than after them. Stopped before the pool closes, since defers run
	// last-in first-out.
	stopMetrics, err := startMetrics(ctx, cfg.MetricsAddress, deps.listen, pool)
	if err != nil {
		return err
	}
	defer stopMetrics()

	if err := deps.migratePostgres(ctx, pool); err != nil {
		return fmt.Errorf("migrate postgres: %w", err)
	}

	// OpenFGA's schema is versioned by OpenFGA, so it is migrated separately
	// from the application's and from its own DSN rather than the pool.
	if err := deps.migrateAuthorization(ctx, cfg.PostgresURL); err != nil {
		return fmt.Errorf("migrate authorization: %w", err)
	}

	// After both migrations, because the embedded server resolves its store and
	// model against the schema they create. Before the service, because every
	// authorization answer comes from it, and before firstAdmins, which writes
	// to it.
	auth, err := deps.newAuthorization(ctx, pool, cfg.Security.OpenFGA.StoreName)
	if err != nil {
		return fmt.Errorf("start authorization: %w", err)
	}
	defer auth.Close()

	specs, err := queue.NewSpecRegistry(app.QueueSpecs()...)
	if err != nil {
		return fmt.Errorf("build queue specs: %w", err)
	}

	var credentialCipher *encryption.Cipher
	if !cfg.CredentialEncryptionKey.Empty() {
		credentialCipher, err = encryption.NewCipher(cfg.CredentialEncryptionKey.Value())
		if err != nil {
			return fmt.Errorf("create credential cipher: %w", err)
		}
	}
	store, err := deps.newStore(pool, specs, credentialCipher, sessionSealer)
	if err != nil {
		return fmt.Errorf("wire service: %w", err)
	}

	// The signing key is kept encrypted with the credential cipher, so an
	// install without one has no workload identity issuer: its /oidc documents
	// answer 404 and a run that asks for AWS workload identity fails saying
	// why. A key that is stored but won't open stops the start instead.
	var workloadIssuer *workloadidentity.Issuer
	if credentialCipher != nil {
		workloadIssuer, err = workloadidentity.Load(ctx, store.EnsureWorkloadIdentityKeys, cfg.Security.WorkloadIdentityIssuer.String(), time.Now)
		if err != nil {
			return fmt.Errorf("load workload identity issuer: %w", err)
		}
	}

	logReader, err := deps.newLogReader(cfg.ArtifactStore)
	if err != nil {
		return fmt.Errorf("wire log reader: %w", err)
	}
	// Before the control worker: an API that takes run activities but cannot
	// end a log's stream leaves its viewers watching a command already over.
	liveLogs, err := deps.dialLiveLogs(ctx, cfg.ValkeyURL)
	if err != nil {
		return fmt.Errorf("live logs: %w", err)
	}
	defer liveLogs.Close()
	liveLogReaders, err := deps.dialLiveLogReaders(ctx, cfg.ValkeyURL)
	if err != nil {
		return fmt.Errorf("live log readers: %w", err)
	}
	defer liveLogReaders.Close()
	service := deps.newService(app.Service{
		Authorization:            auth,
		Work:                     store,
		Stacks:                   store,
		StackOverview:            store,
		StackTemplates:           store,
		Credentials:              optionalPort[app.CredentialRepository](store),
		CredentialCipher:         optionalPort[app.CredentialCipher](store),
		AWSConnections:           store,
		StackTemplateInstaller:   store,
		TemplateRuns:             store,
		TemplateRevisionMetadata: store,
		TemplateRevisions:        store,
		Templates:                store,
		TemplateRunLogs:          logReader,
		TemplateRunLogMetadata:   store,
		PlanChanges:              optionalPort[app.PlanChangeRepository](store),
		Audit:                    store,
		Users:                    store,
	})

	sessions, err := requiredPort[authentication.SessionStore](store)
	if err != nil {
		return fmt.Errorf("wire session store: %w", err)
	}

	// Before serving, not alongside it: a preview whose admins weren't made
	// answers 403 to everyone, and nothing there says why.
	if err := firstAdmins(ctx, app.PlatformAdmins{Work: store, Authorization: auth, TenantID: cfg.Security.TenantID}, cfg.Security.FirstAdminIDs); err != nil {
		return err
	}
	// Before serving too: until it has run, a stack from before the template
	// catalog leaves its people unable to read templates.
	stacks, err := store.ListStacks(ctx, cfg.Security.TenantID, nil)
	if err != nil {
		return fmt.Errorf("list stacks for the template catalog: %w", err)
	}
	if err := bootstrap.SeedCatalog(ctx, auth, cfg.Security.TenantID, stacks); err != nil {
		return err
	}

	// Before the handler, which reports on it at /readyz; closed after the
	// control plane stops using it, since defers run last-in first-out.
	temporalClient, err := deps.dialTemporal(ctx, temporal.Config{
		Address:   cfg.TemporalAddress,
		Namespace: cfg.TemporalNamespace,
	})
	if err != nil {
		return fmt.Errorf("dial temporal: %w", err)
	}
	defer temporalClient.Close()

	handler := api.NewAuthenticatedServer(service, cfg.Security.TenantID,
		api.WithQueueReader(store),
		api.WithLiveLogs(deps.newLiveLogSubscriber(liveLogReaders)),
		api.WithAuth(api.AuthConfig{
			Flow:                flow,
			Verifier:            verifier,
			LogoutTokenVerifier: verifier,
			Sealer:              sessionSealer,
			PublicURL:           publicURL,
			SecureCookies:       cfg.Environment == config.EnvironmentProduction,
			Sessions:            sessions,
			SessionAbsoluteTTL:  cfg.Security.SessionAbsoluteTTL,
			SessionIdleTTL:      cfg.Security.SessionIdleTTL,
		}),
		api.WithWorkloadIdentity(workloadIssuer),
		api.WithVersion(ownVersion),
		api.WithReadiness(readinessTimeout,
			// Every request reads its session from Postgres, and authorization
			// answers from it too: without it the api can serve nothing.
			api.Dependency{Name: "postgres", Check: pool.Ping, Essential: true},
			// Without Temporal no run or sync starts or moves on, but every
			// page still loads.
			api.Dependency{Name: "temporal", Check: func(ctx context.Context) error {
				_, err := temporalClient.CheckHealth(ctx, &client.CheckHealthRequest{})
				return err
			}},
			// Without Valkey a running command's output stops streaming.
			api.Dependency{Name: "valkey", Check: func(ctx context.Context) error { return liveLogs.Ping(ctx).Err() }},
		),
	)
	// Expired rows are swept alongside serving rather than by a separate job:
	// the API is the only process that writes sessions, and a row nobody
	// deletes keeps an encrypted ID token forever. It stops with the server,
	// and a sweep in flight when ctx is cancelled fails harmlessly.
	reaperCtx, stopReaper := context.WithCancel(ctx)
	defer stopReaper()
	go authentication.ReapSessions(reaperCtx, sessions, authentication.DefaultSessionReapInterval, nil)

	// The log reader is the artifact store's, which also holds what each
	// plan's executor uploaded of its resource changes; the var _ assertion
	// under the imports keeps that true at compile time.
	planChanges, _ := logReader.(activities.PlanChangesReader)
	stopControlPlane, err := startControlPlane(ctx, cfg, deps, temporalClient, store, liveLogs, planChanges, workloadIssuer, service)
	if err != nil {
		return err
	}
	defer stopControlPlane()

	// Live log streams end as the process stops: http.Server.Shutdown waits
	// for handlers, and a stream would otherwise hold it to its timeout for
	// as long as anyone is watching a run.
	stopLiveStreams := context.AfterFunc(ctx, handler.CloseLiveStreams)
	defer stopLiveStreams()

	listener, err := deps.listen(ctx, cfg.HTTPAddress)
	if err != nil {
		return fmt.Errorf("listen api: %w", err)
	}
	if err := serve(ctx, "api", listener, handler); err != nil {
		return fmt.Errorf("serve api: %w", err)
	}

	return nil
}

// startControlPlane runs the half of the control plane that is not HTTP: the
// Temporal worker on the control queue, which executes both workflows and the
// activities that write product state, and the queue loop, which turns
// committed intents into workflow starts and signals.
//
// It lives in the API because every piece of it needs the database and the
// keys, and the process that runs tenant Terraform must hold neither. The
// returned function stops the queue loop, then the worker; the caller owns
// the Temporal client and closes it after.
func startControlPlane(ctx context.Context, cfg config.APIConfig, deps apiDependencies, temporalClient client.Client, store appRepositories, live logsink.Stream, planChanges activities.PlanChangesReader, identity *workloadidentity.Issuer, poller templatePoller) (func(), error) {
	control, err := requiredPort[controlStore](store)
	if err != nil {
		return nil, fmt.Errorf("wire control plane store: %w", err)
	}

	// A nil interface, not a typed nil pointer, when no App is configured.
	var gitHubTokens githubrepo.TokenSource
	if cfg.GitHubApp.Enabled() {
		privateKey, err := githubapp.ParsePrivateKey(cfg.GitHubApp.PrivateKey.Value())
		if err != nil {
			// Unreachable in practice: LoadAPIConfig parses the same key.
			return nil, fmt.Errorf("parse github app private key: %w", err)
		}
		gitHubTokens = githubapp.NewTokenSource(githubapp.NewClient(cfg.GitHubApp.AppID, privateKey))
	}

	// TODO: no session worker here?
	worker := deps.newWorker(temporalClient, domain.ControlTaskQueue, temporalworker.Options{})
	deps.registerControl(worker, control, gitHubTokens, live, planChanges, identity, poller)
	controller, err := deps.newQueueController(control, deps.newDispatcher(temporalClient, temporal.DispatcherOptions{
		TerraformTimeout: cfg.TerraformTimeout,
	}))
	if err != nil {
		return nil, fmt.Errorf("build queue controller: %w", err)
	}
	if err := worker.Start(); err != nil {
		return nil, fmt.Errorf("start control worker: %w", err)
	}
	// Polling is not essential: without its schedule, a template syncs when
	// someone presses Sync, as it always has.
	if err := temporal.SyncTemplatePollSchedule(ctx, temporalClient.ScheduleClient(), cfg.TemplatePollInterval); err != nil {
		slog.WarnContext(ctx, "template poll schedule not set: templates sync only when someone presses Sync", "error", err)
	}

	controllerCtx, cancelController := context.WithCancel(ctx)
	controllerDone := make(chan struct{})
	go func() {
		defer close(controllerDone)
		controller.Run(controllerCtx)
	}()

	return func() {
		cancelController()
		<-controllerDone
		worker.Stop()
	}, nil
}

// readinessTimeout bounds /readyz: long enough for a busy dependency to
// answer, and well inside the 5 second timeout the Helm chart's and the
// release compose file's probes give it, so a slow inessential check can't
// fail the probe by making it late.
const readinessTimeout = 2 * time.Second

// listen binds address now, in the caller, so a port that is taken fails the
// start with its error rather than a goroutine serving on it.
func listen(ctx context.Context, address string) (net.Listener, error) {
	var listenConfig net.ListenConfig
	return listenConfig.Listen(ctx, "tcp", address)
}

// serve serves handler on listener until ctx is done, then gives the requests
// in flight 5 seconds to finish, and returns once they have or the time is
// up: what the callers close after it, the pool first of all, is what those
// requests are using. name is the listener's in the log: the api's own, or
// the metrics one.
func serve(ctx context.Context, name string, listener net.Listener, handler http.Handler) error {
	slog.InfoContext(ctx, name+" listening", "address", listener.Addr().String())

	server := &http.Server{
		Handler: handler,
		// Bounds how long a client may take to send its headers, so slow
		// clients cannot hold connections open indefinitely.
		ReadHeaderTimeout: 10 * time.Second,
	}

	// Serve returns the moment Shutdown is called, not when its drain ends,
	// so the drain is waited for below. Cancelled when Serve fails on its own
	// as well, so the goroutine ends either way and the requests a failed
	// server still had get the same drain.
	serveCtx, cancel := context.WithCancel(ctx)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-serveCtx.Done()
		// ctx may be done here; shutdown needs a live context of its own.
		shutdownCtx, cancelShutdown := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancelShutdown()
		if err := server.Shutdown(shutdownCtx); err != nil {
			// The deadline, with requests still running: the process goes on
			// to close what they use, so they fail. Said here, because they
			// die without a word of their own.
			slog.WarnContext(ctx, name+" stopped with requests still in flight", "error", err)
		}
	}()

	err := server.Serve(listener)
	cancel()
	<-drained
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
