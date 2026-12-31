// Package server implements the gRPC server for the daemon.
package server

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/improbable-eng/grpc-web/go/grpcweb"
	"github.com/posthog/posthog-go"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
	"google.golang.org/grpc"

	"github.com/watchfire-io/watchfire/internal/analytics"
	"github.com/watchfire-io/watchfire/internal/buildinfo"
	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/agent"
	"github.com/watchfire-io/watchfire/internal/daemon/agent/prompts"
	"github.com/watchfire-io/watchfire/internal/daemon/discord"
	"github.com/watchfire-io/watchfire/internal/daemon/echo"
	"github.com/watchfire-io/watchfire/internal/daemon/insights"
	"github.com/watchfire-io/watchfire/internal/daemon/metrics"
	"github.com/watchfire-io/watchfire/internal/daemon/notify"
	"github.com/watchfire-io/watchfire/internal/daemon/project"
	"github.com/watchfire-io/watchfire/internal/daemon/relay"
	"github.com/watchfire-io/watchfire/internal/daemon/task"
	"github.com/watchfire-io/watchfire/internal/daemon/telegram"
	"github.com/watchfire-io/watchfire/internal/daemon/tray"
	"github.com/watchfire-io/watchfire/internal/daemon/watcher"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

// Server is the daemon's gRPC server with gRPC-Web support.
type Server struct {
	changes        *changeHub // tells clients what changed (v12)
	grpcServer     *grpc.Server
	grpcWebWrapper *grpcweb.WrappedGrpcServer
	httpServer     *http.Server
	listener       net.Listener
	port           int
	projectManager *project.Manager
	taskManager    *task.Manager
	agentManager   *agent.Manager
	sessions       *sessionService // v11 — shared with the Telegram bridge's session seam
	watcher        *watcher.Watcher
	notifyBus      *notify.Bus
	digestRunner   *digestRunner
	prTracker      *prTracker // v11 — keeps tasks' pull request status current
	relayDispatch  *relay.Dispatcher
	relayCancel    context.CancelFunc
	echoServer     *echo.Server
	echoCancel     context.CancelFunc
	// v8.x Echo — Discord slash-command auto-registrar. nil when the
	// inbound config does not (yet) carry a Discord app id + bot token,
	// or when the gateway client has been torn down for restart.
	discordRegistrar *discord.Registrar
	discordGwCancel  context.CancelFunc
	// v10.0 Torch — Telegram long-poll bridge. nil unless Telegram is
	// enabled AND a bot token resolves from the keyring. The pairing
	// manager is server-owned (not bridge-owned) so a bridge restart on
	// config save doesn't strand an in-flight pairing code.
	telegramBridge  *telegram.Bridge
	telegramCancel  context.CancelFunc
	telegramPairing *telegram.Pairing
	integrationsSvc *integrationsService
	updateState     UpdateState
	stopJournal     chan struct{}
	stopRequested   chan struct{}
	stopOnce        sync.Once
	token           string // bearer token every RPC must carry (see auth.go)
}

// New creates a new server listening on the specified port of the loopback
// interface. Other machines cannot reach it.
// Pass port 0 for dynamic allocation.
func New(port int) (*Server, error) {
	listener, err := (&net.ListenConfig{}).Listen(context.TODO(), "tcp", fmt.Sprintf("%s:%d", loopbackHost, port))
	if err != nil {
		return nil, fmt.Errorf("failed to listen: %w", err)
	}

	// Get actual port if dynamically allocated
	actualPort := listener.Addr().(*net.TCPAddr).Port

	token, err := newAccessToken()
	if err != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("failed to create access token: %w", err)
	}
	changes := newChangeHub()
	grpcServer := grpc.NewServer(authServerOptions(token, changes)...)

	if sandboxErr := config.EnsureSandboxDefault(agent.SandboxAvailable()); sandboxErr != nil {
		log.Printf("[settings] could not store the sandbox setting: %v", sandboxErr)
	}

	// Initialize analytics
	if installID, loadErr := config.LoadInstallationID(); loadErr == nil {
		analytics.Init(buildinfo.PostHogKey, installID, buildinfo.Version)
	}
	analytics.Track("daemon_started", posthog.NewProperties().Set("origin", "daemon"))

	// What the previous daemon was running, read before this one writes its
	// own journal over it (see recovery.go).
	previous, journalErr := config.LoadAgentState()
	if journalErr != nil {
		log.Printf("[recovery] could not read the run journal: %v", journalErr)
		previous = models.NewAgentState()
	}

	// Create managers
	projectMgr := project.NewManager()
	taskMgr := task.NewManager()
	agentMgr := agent.NewManager()

	// Notification bus — fans run-complete (and, in 0049, task-failed) events
	// out to in-process subscribers. The headless `notifications.log` fallback
	// is appended unconditionally; the bus is the live channel for the GUI's
	// gRPC subscription (added in 0049's NotificationService.Subscribe RPC).
	notifyBus := notify.NewBus()
	agentMgr.SetNotifyBus(notifyBus)
	agentMgr.SetOnStateChange(func(projectID string) { changes.publish(projectID, topicSessions) })

	// Create and start file watcher
	w, err := watcher.New()
	if err != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("failed to create watcher: %w", err)
	}
	if startErr := w.Start(); startErr != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("failed to start watcher: %w", startErr)
	}

	// Auto-watch all registered projects
	if index, err := config.LoadProjectsIndex(); err == nil {
		for _, entry := range index.Projects {
			if watchErr := w.WatchProject(entry.ProjectID, entry.Path); watchErr != nil {
				config.ProjectLogf(entry.ProjectID, "Warning: failed to watch project: %v", watchErr)
			}
		}
	}

	// Wire on-task-done callback for git merge + worktree cleanup.
	// v7.0 Relay extends the merge path with an opt-in GitHub auto-PR flow:
	// when the project is in `IntegrationsConfig.GitHub.AutoPRApplies`, the
	// task branch is pushed and a PR is opened via `gh api` instead of being
	// merged silently. See `internal/daemon/agent/taskdone.go` for the
	// decision logic and the silent-merge fallback semantics.
	// v5.0 — returns a TaskDoneResult; chaining advances iff Outcome ==
	// TaskDoneOK. A TaskDoneMergeFailed outcome triggers
	// emitTaskDoneFailure in the manager so the dashboard "needs attention"
	// chip and the Pulse notification path both surface a stalled run-all.
	agentMgr.SetOnTaskDoneFn(func(projectPath string, taskNumber int, worktreePath string) agent.TaskDoneResult {
		return agent.HandleTaskDone(projectPath, taskNumber, worktreePath, notifyBus)
	})

	// Wire watch-project callback so chained agents re-watch the project
	// (picks up directories like .watchfire/tasks/ created during earlier phases)
	agentMgr.SetWatchProjectFn(func(projectID, projectPath string) {
		_ = w.WatchProject(projectID, projectPath)
	})

	// Wire next-task callback for start-all and wildfire modes
	nextTask := func(projectID, projectPath string, mode agent.Mode, phase agent.WildfirePhase, rows, cols int) (*agent.StartOptions, error) {
		proj, err := config.LoadProject(projectPath)
		if err != nil {
			return nil, err
		}

		switch mode {
		// Start-all mode: chain through ready tasks only
		case agent.ModeStartAll:
			// v11 — skip tasks another session of this project is already
			// working on (parallel lanes), and tasks that are sessions.
			t := nextReadyTask(taskMgr, projectPath, agentMgr.BusyTasks(projectID))
			if t == nil {
				return nil, nil // No more ready tasks — start-all done
			}
			userPrompt, systemPrompt := agent.ComposeTaskPrompts(projectPath, proj, t)
			return &agent.StartOptions{
				ProjectID:        projectID,
				ProjectName:      proj.Name,
				ProjectPath:      projectPath,
				ProjectColor:     proj.Color,
				Mode:             agent.ModeStartAll,
				TaskNumber:       t.TaskNumber,
				TaskTitle:        t.Title,
				TaskPrompt:       userPrompt,
				TaskSystemPrompt: systemPrompt,
				Rows:             rows,
				Cols:             cols,
			}, nil

		// Wildfire mode: three-phase state machine
		case agent.ModeWildfire:
			// 1. Check for ready tasks → Execute phase
			if t := nextReadyTask(taskMgr, projectPath, agentMgr.BusyTasks(projectID)); t != nil {
				userPrompt, systemPrompt := agent.ComposeTaskPrompts(projectPath, proj, t)
				return &agent.StartOptions{
					ProjectID:        projectID,
					ProjectName:      proj.Name,
					ProjectPath:      projectPath,
					ProjectColor:     proj.Color,
					Mode:             agent.ModeWildfire,
					WildfirePhase:    agent.WildfirePhaseExecute,
					TaskNumber:       t.TaskNumber,
					TaskTitle:        t.Title,
					TaskPrompt:       userPrompt,
					TaskSystemPrompt: systemPrompt,
					Rows:             rows,
					Cols:             cols,
				}, nil
			}

			// 2. Check for draft tasks → Refine phase
			draftStatus := string(models.TaskStatusDraft)
			draftTasks, err := taskMgr.ListTasks(projectPath, task.ListOptions{Status: &draftStatus, QueueOnly: true})
			if err != nil {
				return nil, err
			}
			if len(draftTasks) > 0 {
				t := draftTasks[0]
				return &agent.StartOptions{
					ProjectID:        projectID,
					ProjectName:      proj.Name,
					ProjectPath:      projectPath,
					ProjectColor:     proj.Color,
					Mode:             agent.ModeWildfire,
					WildfirePhase:    agent.WildfirePhaseRefine,
					TaskNumber:       t.TaskNumber,
					TaskTitle:        t.Title,
					TaskPrompt:       prompts.ComposeWildfireRefineUserPrompt(t.TaskNumber, t.Title),
					TaskSystemPrompt: prompts.ComposeWildfireRefineSystemPrompt(proj, t.TaskNumber, t.Title, t.Prompt, t.AcceptanceCriteria),
					Rows:             rows,
					Cols:             cols,
				}, nil
			}

			// 3. If previous phase was Generate → wildfire complete, transition to chat
			if phase == agent.WildfirePhaseGenerate {
				return &agent.StartOptions{
					ProjectID:    projectID,
					ProjectName:  proj.Name,
					ProjectPath:  projectPath,
					ProjectColor: proj.Color,
					Mode:         agent.ModeChat,
					Rows:         rows,
					Cols:         cols,
				}, nil
			}

			// 4. Otherwise → Generate phase
			return &agent.StartOptions{
				ProjectID:        projectID,
				ProjectName:      proj.Name,
				ProjectPath:      projectPath,
				ProjectColor:     proj.Color,
				Mode:             agent.ModeWildfire,
				WildfirePhase:    agent.WildfirePhaseGenerate,
				TaskPrompt:       prompts.ComposeWildfireGenerateUserPrompt(),
				TaskSystemPrompt: prompts.ComposeWildfireGenerateSystemPrompt(proj),
				Rows:             rows,
				Cols:             cols,
			}, nil

		default:
			return nil, nil
		}
	}
	agentMgr.SetNextTaskFn(nextTask)

	// Wrap gRPC server with gRPC-Web for Electron GUI access
	grpcWebWrapper := grpcweb.WrapServer(grpcServer,
		grpcweb.WithOriginFunc(allowedOrigin),
	)

	srv := &Server{
		grpcServer:     grpcServer,
		grpcWebWrapper: grpcWebWrapper,
		listener:       listener,
		port:           actualPort,
		token:          token,
		stopRequested:  make(chan struct{}),
		projectManager: projectMgr,
		taskManager:    taskMgr,
		agentManager:   agentMgr,
		watcher:        w,
		notifyBus:      notifyBus,
		changes:        changes,
		digestRunner:   newDigestRunner(notifyBus),
	}

	// v7.0 Relay outbound dispatcher — subscribes to the same notify.Bus
	// the GUI / tray consume; fans each notification out to every
	// configured adapter (Webhook / Slack / Discord) with retry +
	// circuit-breaker. The factory re-reads integrations.yaml so the
	// watcher's EventIntegrationsChanged path can call Reload() without
	// daemon restart.
	srv.relayDispatch = relay.NewDispatcher(
		notifyBus,
		resolveNotificationPayload,
		buildRelayAdapters,
	)
	relayCtx, relayCancel := context.WithCancel(context.Background())
	srv.relayCancel = relayCancel
	go srv.relayDispatch.Run(relayCtx)

	// Register services with generated proto descriptors
	pb.RegisterProjectServiceServer(grpcServer, &projectService{manager: projectMgr, agentMgr: agentMgr})
	pb.RegisterTaskServiceServer(grpcServer, &taskService{manager: taskMgr})
	pb.RegisterDaemonServiceServer(grpcServer, &daemonService{server: srv, changes: changes})
	pb.RegisterAgentServiceServer(grpcServer, &agentService{manager: agentMgr, watcher: w})
	srv.sessions = &sessionService{manager: agentMgr, tasks: taskMgr, watcher: w, bus: notifyBus}
	pb.RegisterSessionServiceServer(grpcServer, srv.sessions)
	pb.RegisterReviewServiceServer(grpcServer, &reviewService{sessions: srv.sessions})
	inboxSince()
	pb.RegisterLogServiceServer(grpcServer, &logService{projectMgr: projectMgr})
	pb.RegisterBranchServiceServer(grpcServer, &branchService{})
	pb.RegisterSettingsServiceServer(grpcServer, &settingsService{})
	pb.RegisterNotificationServiceServer(grpcServer, &notificationService{bus: notifyBus})
	pb.RegisterInsightsServiceServer(grpcServer, newInsightsService())
	srv.integrationsSvc = newIntegrationsService()
	pb.RegisterIntegrationsServiceServer(grpcServer, srv.integrationsSvc)

	// v8.0 Echo — inbound HTTP listener. Reads `Inbound` block from
	// integrations.yaml; binds to 127.0.0.1:8765 by default. Bind failure
	// logs ERROR but doesn't abort daemon startup; the failure is
	// surfaced via IntegrationsService.GetInboundStatus so the GUI's
	// "Listening status" pill turns red.
	srv.startEchoServer()
	srv.startDiscordRegistrar()
	srv.telegramPairing = telegram.NewPairing()
	srv.startTelegramBridge()
	srv.integrationsSvc.bindEchoServer(srv)

	// Start watcher event processing loop
	go srv.processWatcherEvents()

	// Start background update check
	srv.startUpdateCheck()

	// Start the v6.0 Ember weekly-digest scheduler. Self-gates internally
	// against `defaults.notifications.events.weekly_digest`, so leaving it
	// running unconditionally is fine; the gate suppresses the emit, the
	// runner still persists the rendered digest under ~/.watchfire/digests/.
	srv.prTracker = newPRTracker(agentMgr, notifyBus)
	srv.prTracker.Start()
	if srv.digestRunner != nil {
		srv.digestRunner.Start()
	}

	srv.httpServer = srv.newHTTPServer()

	srv.stopJournal = make(chan struct{})
	go srv.journalHeartbeat(srv.stopJournal)
	srv.recoverRuns(previous, nextTask)

	return srv, nil
}

// Port returns the port the server is listening on.
func (s *Server) Port() int {
	return s.port
}

// Token returns the access token clients must send with every call.
func (s *Server) Token() string {
	return s.token
}

// AgentManager returns the agent manager.
func (s *Server) AgentManager() *agent.Manager {
	return s.agentManager
}

// Serve starts serving requests. This blocks until Stop is called.
func (s *Server) Serve() error {
	return s.httpServer.Serve(s.listener)
}

// newHTTPServer builds the server for both native gRPC (CLI/TUI) and
// gRPC-Web (Electron GUI), on the same port using h2c content-type
// negotiation.
func (s *Server) newHTTPServer() *http.Server {
	// Handler that routes gRPC-Web requests to the wrapper,
	// and native gRPC requests to the gRPC server directly.
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.grpcWebWrapper.IsGrpcWebRequest(r) ||
			s.grpcWebWrapper.IsAcceptableGrpcCorsRequest(r) {
			s.grpcWebWrapper.ServeHTTP(w, r)
			return
		}
		// Native gRPC (content-type: application/grpc)
		if r.ProtoMajor == 2 && strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc") {
			s.grpcServer.ServeHTTP(w, r)
			return
		}
		// Fallback: try gRPC-Web wrapper (handles preflight etc.)
		s.grpcWebWrapper.ServeHTTP(w, r)
	})

	// h2c allows HTTP/2 cleartext (no TLS) — required for native gRPC
	h2cHandler := h2c.NewHandler(localOnly(handler), &http2.Server{})

	return &http.Server{Handler: h2cHandler}
}

// Stop gracefully stops the server.
func (s *Server) Stop() {
	// Flush analytics
	analytics.Close()
	// Stop weekly-digest scheduler (no-op if not started).
	if s.prTracker != nil {
		s.prTracker.Stop()
	}
	if s.digestRunner != nil {
		s.digestRunner.Stop()
	}
	// Stop the v7.0 Relay dispatcher before the bus drains so the
	// goroutine exits cleanly. Cancel the run context first to nudge
	// the in-flight Send out of any retry sleep, then wait for Stop().
	if s.relayCancel != nil {
		s.relayCancel()
	}
	if s.relayDispatch != nil {
		s.relayDispatch.Stop()
	}
	// Stop the v8.0 Echo inbound listener so the bind address frees
	// before the daemon exits.
	if s.echoCancel != nil {
		s.echoCancel()
	}
	// Tear down the v8.x Discord auto-registrar's gateway connection.
	if s.discordGwCancel != nil {
		s.discordGwCancel()
	}
	// Tear down the v10.0 Torch Telegram long-poll bridge.
	if s.telegramCancel != nil {
		s.telegramCancel()
	}
	if s.stopJournal != nil {
		close(s.stopJournal)
		s.stopJournal = nil
	}
	// Stop watcher before agents (prevents new task-done events during shutdown)
	if s.watcher != nil {
		s.watcher.Stop()
	}
	// Stop all running agents
	s.agentManager.StopAll()
	// Shut down HTTP server (which serves both native gRPC and gRPC-Web)
	//
	// Both graceful paths wait for open requests to finish, and a connected
	// GUI or TUI holds streaming subscriptions (terminal output, agent
	// issues, focus events) open for as long as it runs — so an unbounded
	// wait left a daemon that had stopped serving but never exited whenever
	// a client was attached. Give in-flight calls a moment, then close.
	if s.httpServer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
		if err := s.httpServer.Shutdown(ctx); err != nil {
			_ = s.httpServer.Close()
		}
		cancel()
	}
	stopped := make(chan struct{})
	go func() {
		s.grpcServer.GracefulStop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(shutdownGrace):
		s.grpcServer.Stop()
	}
}

// shutdownGrace is how long Stop waits for open requests before closing
// connections under them.
const shutdownGrace = 3 * time.Second

// startEchoServer (v8.0 Echo) launches the inbound HTTP listener in a
// background goroutine. Reads the persisted InboundConfig from
// integrations.yaml; bind failure is logged but does not abort daemon
// startup — the failure is surfaced through GetInboundStatus so the
// settings UI's "Listening status" pill can flip red.
func (s *Server) startEchoServer() {
	cfg, err := config.LoadIntegrations()
	if err != nil {
		log.Printf("WARN: echo: load integrations failed: %v — starting with default inbound config", err)
		cfg = models.NewIntegrationsConfig()
	}
	srv := echo.New(cfg.Inbound, log.Default())
	s.registerInboundProviderHandlers(srv, cfg.Inbound)
	ctx, cancel := context.WithCancel(context.Background())
	s.echoServer = srv
	s.echoCancel = cancel
	go func() {
		if runErr := srv.Run(ctx); runErr != nil {
			log.Printf("ERROR: echo: %v", runErr)
		}
	}()
}

// registerInboundProviderHandlers wires the v5.0+ inbound webhook
// handlers (GitHub + GitLab + Bitbucket) and — since v10.0 Torch — the
// Slack slash-command / interactivity and Discord interactions handlers
// onto the Echo server. Each handler is registered only when the
// inbound config carries the corresponding secret reference — this
// keeps the surface to the providers the user has actually configured
// and avoids a 401-flood from a misrouted scanner. Registration is not
// activation: with no inbound config the echo mux serves exactly the
// health route, byte-for-byte as before.
//
// `Inbound.GitHost` selects which Git host this Watchfire is paired
// with; the other handlers stay registered regardless because their
// matching upstream may still legitimately POST (e.g. a project mixing
// GitLab CI with a GitHub Actions runner). The host selector is
// purely informational here — the v7.0 outbound `OpenPR` path consults
// it to drive `gh --hostname`.
//
// The notify bus is threaded through so the GitHub handler can emit a
// RUN_COMPLETE notification on a successful PR-merge flush. GitLab and
// Bitbucket do not emit on flush — their inbound paths are reachable
// from non-auto-PR projects, and the user-visible "merged" signal there
// flows through the existing watcher → handleTaskChanged path.
func (s *Server) registerInboundProviderHandlers(srv *echo.Server, in models.InboundConfig) {
	bus := s.notifyBus
	flush := newTaskFlusher()
	if in.GitHubSecretRef != "" {
		ref := in.GitHubSecretRef
		gh := echo.NewGitHubHandler(echo.GitHubHandlerConfig{
			ResolveSecret: echo.ResolveGitHubSecretFromKeyring(func() (string, error) {
				v, ok := config.LookupIntegrationSecret(ref)
				if !ok {
					return "", fmt.Errorf("github HMAC secret not in keyring")
				}
				return v, nil
			}),
			Idempotency:     echo.NewCache(0, 0),
			FlushTask:       flush,
			EmitRunComplete: echo.EmitRunCompleteToBus(bus),
			RefundOnReplay: func(r *http.Request) {
				srv.RefundRateLimit(r)
			},
			RecordDelivery: func() { srv.RecordDelivery("github") },
			Logger:         log.Default(),
		})
		srv.RegisterProvider(http.MethodPost, "/echo/github/webhook", gh)
		log.Printf("INFO: echo: github webhook handler registered")
	}
	if in.GitLabSecretRef != "" {
		ref := in.GitLabSecretRef
		gh := echo.NewGitLabHandler(echo.GitLabHandlerConfig{
			ResolveSharedToken: echo.ResolveSharedTokenFromKeyring(func() (string, error) {
				v, ok := config.LookupIntegrationSecret(ref)
				if !ok {
					return "", fmt.Errorf("gitlab shared token not in keyring")
				}
				return v, nil
			}),
			Idempotency: echo.NewCache(0, 0),
			FlushTask:   flush,
			RefundOnReplay: func(r *http.Request) {
				srv.RefundRateLimit(r)
			},
			RecordDelivery: func() { srv.RecordDelivery("gitlab") },
			Logger:         log.Default(),
		})
		srv.RegisterProvider(http.MethodPost, "/echo/gitlab/webhook", gh)
		log.Printf("INFO: echo: gitlab webhook handler registered")
	}
	if in.BitbucketSecretRef != "" {
		ref := in.BitbucketSecretRef
		bh := echo.NewBitbucketHandler(echo.BitbucketHandlerConfig{
			ResolveSecret: echo.ResolveSecretFromKeyring(func() (string, error) {
				v, ok := config.LookupIntegrationSecret(ref)
				if !ok {
					return "", fmt.Errorf("bitbucket HMAC secret not in keyring")
				}
				return v, nil
			}),
			Idempotency: echo.NewCache(0, 0),
			FlushTask:   flush,
			RefundOnReplay: func(r *http.Request) {
				srv.RefundRateLimit(r)
			},
			RecordDelivery: func() { srv.RecordDelivery("bitbucket") },
			Logger:         log.Default(),
		})
		srv.RegisterProvider(http.MethodPost, "/echo/bitbucket/webhook", bh)
		log.Printf("INFO: echo: bitbucket webhook handler registered")
	}
	// v10.0 Torch — Slack slash commands + interactivity. Written and
	// tested in v5.x but never registered until now. Gated on the same
	// pattern as the Git hosts: the handler only exists on the mux when
	// the signing-secret reference is configured, and the secret itself
	// resolves through the keyring per request so a rotation in Settings
	// takes effect without a daemon restart.
	if in.SlackSecretRef != "" {
		ref := in.SlackSecretRef
		resolveSlackSecret := echo.ResolveSigningSecretFromKeyring(func() (string, error) {
			v, ok := config.LookupIntegrationSecret(ref)
			if !ok {
				return "", fmt.Errorf("slack signing secret not in keyring")
			}
			return v, nil
		})
		cmds := echo.NewSlackCommandsHandler(echo.SlackCommandsHandlerConfig{
			ResolveSigningSecret: resolveSlackSecret,
			Idempotency:          echo.NewCache(0, 0),
			CommandContextFor:    s.slackCommandContextFor,
			RefundOnReplay: func(r *http.Request) {
				srv.RefundRateLimit(r)
			},
			RecordDelivery: func() { srv.RecordDelivery("slack") },
			Logger:         log.Default(),
		})
		srv.RegisterProvider(http.MethodPost, "/echo/slack/commands", cmds)
		interactivity := echo.NewSlackInteractivityHandler(echo.SlackHandlerConfig{
			ResolveSigningSecret: resolveSlackSecret,
			Idempotency:          echo.NewCache(0, 0),
			CommandContextFor:    s.slackCommandContextFor,
			RefundOnReplay: func(r *http.Request) {
				srv.RefundRateLimit(r)
			},
			Logger: log.Default(),
		})
		srv.RegisterProvider(http.MethodPost, "/echo/slack/interactivity", interactivity)
		log.Printf("INFO: echo: slack commands + interactivity handlers registered")
	}
	// v10.0 Torch — Discord interactions. Same registration ≠ activation
	// contract: only present on the mux when the application's Ed25519
	// public-key reference is configured.
	if in.DiscordPublicKeyRef != "" {
		ref := in.DiscordPublicKeyRef
		dh := echo.NewDiscordHandler(echo.DiscordHandlerConfig{
			ResolvePublicKey: echo.ResolvePublicKeyFromHex(func() (string, error) {
				v, ok := config.LookupIntegrationSecret(ref)
				if !ok {
					return "", fmt.Errorf("discord public key not in keyring")
				}
				return v, nil
			}),
			Idempotency:       echo.NewCache(0, 0),
			CommandContextFor: s.discordCommandContextFor,
			RefundOnReplay: func(r *http.Request) {
				srv.RefundRateLimit(r)
			},
			Logger: log.Default(),
		})
		srv.RegisterProvider(http.MethodPost, "/echo/discord/interactions", dh)
		log.Printf("INFO: echo: discord interactions handler registered")
	}
}

// restartEchoServer tears down the running Echo listener and re-binds
// against the freshly-saved InboundConfig. Used by the
// IntegrationsService.SaveInboundConfig RPC so config edits take effect
// without daemon restart.
func (s *Server) restartEchoServer() {
	if s.echoCancel != nil {
		s.echoCancel()
	}
	s.startEchoServer()
	// SaveInboundConfig may have flipped Discord credentials; restart the
	// auto-registrar so the new bot token / app id takes effect without
	// a daemon bounce.
	s.restartDiscordRegistrar()
}

// startDiscordRegistrar (v8.x Echo) launches the Discord Gateway
// auto-registrar in a background goroutine. No-op when the inbound
// config doesn't carry a Discord application id + bot token: the manual
// `watchfire integrations register-discord` CLI is still available for
// users who don't enable the gateway connection.
func (s *Server) startDiscordRegistrar() {
	cfg, err := config.LoadIntegrations()
	if err != nil {
		log.Printf("WARN: discord registrar: load integrations failed: %v — auto-registration disabled", err)
		return
	}
	in := cfg.Inbound
	if in.Disabled {
		return
	}
	appID := in.DiscordAppID
	if appID == "" {
		return
	}
	if in.DiscordBotTokenRef == "" {
		return
	}
	token, ok := config.LookupIntegrationSecret(in.DiscordBotTokenRef)
	if !ok || token == "" {
		log.Printf("WARN: discord registrar: bot token reference %q not in keyring — auto-registration disabled", in.DiscordBotTokenRef)
		return
	}

	gw := discord.NewGateway(discord.GatewayConfig{
		Token:  token,
		Logger: log.Default(),
	})
	registrar := discord.NewRegistrar(discord.RegistrarConfig{
		Gateway: gw,
		AppID:   appID,
		Token:   token,
		Logger:  log.Default(),
	})

	ctx, cancel := context.WithCancel(context.Background())
	s.discordRegistrar = registrar
	s.discordGwCancel = cancel
	go func() {
		if runErr := gw.Run(ctx); runErr != nil {
			log.Printf("ERROR: discord gateway: %v", runErr)
		}
	}()
	go registrar.Run(ctx)
	log.Printf("INFO: discord registrar: starting auto-registration for app %s", appID)
}

// restartDiscordRegistrar tears down the running gateway connection and
// re-spawns it with the freshly-saved credentials.
func (s *Server) restartDiscordRegistrar() {
	if s.discordGwCancel != nil {
		s.discordGwCancel()
		s.discordGwCancel = nil
	}
	s.discordRegistrar = nil
	s.startDiscordRegistrar()
}

// startTelegramBridge (v10.0 Torch) launches the Telegram long-poll
// bridge in a background goroutine. No-op unless Telegram is enabled in
// integrations.yaml AND the bot token resolves from the keyring — an
// unconfigured install starts no goroutine and dials nothing.
func (s *Server) startTelegramBridge() {
	cfg, err := config.LoadIntegrations()
	if err != nil {
		log.Printf("WARN: telegram bridge: load integrations failed: %v — bridge disabled", err)
		return
	}
	hostname, _ := os.Hostname()
	bridge := telegram.NewFromConfig(cfg, s.telegramPairing, hostname, s.telegramCommandContextFor,
		&agentSessionSource{mgr: s.agentManager},
		&agentRunController{mgr: s.agentManager, watcher: s.watcher},
		&telegramAgentSelector{srv: s}, log.Default())
	if bridge == nil {
		return
	}
	if s.sessions != nil {
		bridge.SetSessionController(&telegramSessionController{svc: s.sessions})
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.telegramBridge = bridge
	s.telegramCancel = cancel
	go bridge.Run(ctx)
	log.Printf("INFO: telegram bridge: long-poll started")
}

// restartTelegramBridge tears down the running bridge and re-spawns it
// against the freshly-saved config. Invoked from SaveIntegration /
// DeleteIntegration when the Telegram config changes, mirroring
// restartEchoServer / restartDiscordRegistrar.
func (s *Server) restartTelegramBridge() {
	if s.telegramCancel != nil {
		s.telegramCancel()
		s.telegramCancel = nil
	}
	s.telegramBridge = nil
	s.startTelegramBridge()
}

// TelegramBridge exposes the live bridge for the IntegrationsService
// pairing RPCs. Returns nil when the bridge is not running (Telegram
// disabled or token absent) — callers must nil-check.
func (s *Server) TelegramBridge() *telegram.Bridge { return s.telegramBridge }

// TelegramPairing exposes the server-owned pairing manager.
func (s *Server) TelegramPairing() *telegram.Pairing { return s.telegramPairing }

// DiscordRegistrar exposes the Discord auto-registrar so the
// IntegrationsService can surface per-guild registration status in
// `GetInboundStatus`. Returns nil when the registrar has not been
// configured (no token / app id) — callers must nil-check.
func (s *Server) DiscordRegistrar() *discord.Registrar { return s.discordRegistrar }

// EchoServer exposes the inbound HTTP listener for the integrations
// service handler. Used to populate GetInboundStatus responses.
func (s *Server) EchoServer() *echo.Server { return s.echoServer }

// processWatcherEvents listens for file system events and handles them.
func (s *Server) processWatcherEvents() {
	for event := range s.watcher.Events() {
		// Every relevant fs change can move tray menu state — refresh on
		// the way out. The tray's own debounce coalesces a flurry of events
		// into a single rebuild at ≤ 4 Hz, so this is cheap to call eagerly.
		tray.Refresh()
		switch event.Type {
		case watcher.EventProjectChanged:
			config.ProjectLogf(event.ProjectID, "[project-watch] Project changed (path: %s)", event.Path)
			s.changes.publish(event.ProjectID, topicProject)
		case watcher.EventTaskChanged, watcher.EventTaskCreated, watcher.EventTaskDeleted:
			// Handle both: atomic writes (write tmp → rename) produce Create events
			// even for existing files, so we can't rely on the distinction.
			s.handleTaskChanged(event)
			// Sync next_task_number — agents create task files directly,
			// bypassing the task manager that normally increments it.
			if path := s.projectPathForID(event.ProjectID); path != "" {
				if err := config.SyncNextTaskNumber(path); err != nil {
					config.ProjectLogf(event.ProjectID, "[task-watch] Failed to sync next_task_number: %v", err)
				}
			}
			// v6.0 Ember rollup cache cascade — any task-shape change
			// drops the per-project + global insights caches.
			insights.InvalidateProjectCache(event.ProjectID)
			s.changes.publish(event.ProjectID, topicTasks)
		case watcher.EventRefinePhaseEnded:
			s.handlePhaseEnded(event, agent.WildfirePhaseRefine)
		case watcher.EventGeneratePhaseEnded:
			s.handlePhaseEnded(event, agent.WildfirePhaseGenerate)
		case watcher.EventDefinitionDone:
			s.handleGenerateModeEnded(event, agent.ModeGenerateDefinition)
		case watcher.EventTasksDone:
			s.handleGenerateModeEnded(event, agent.ModeGenerateTasks)
		case watcher.EventRetrofitDone:
			s.handleRetrofitDone(event)
		case watcher.EventGlobalSettingsChanged:
			// Settings are read on demand by gates that consult them
			// (notification dispatch, agent resolution, etc.) — config.LoadSettings
			// is called per-check, so a fresh edit takes effect on the next event
			// without explicit cache invalidation here. Logging confirms the
			// daemon noticed the change, which is useful for diagnosing UX
			// reports of "I changed it but nothing happened."
			log.Printf("[settings-watch] Global settings changed: %s", event.Path)
		case watcher.EventMetricsChanged:
			// v6.0 Ember per-task metrics file write — drop the per-project
			// rollup (and cascade into the fleet `_global.json` cache) so
			// the next insights query recomputes from disk.
			insights.InvalidateProjectCache(event.ProjectID)
		case watcher.EventIntegrationsChanged:
			// v7.0 Relay integrations.yaml write — rebuild the
			// dispatcher's adapter list so URL / mute / event-bitmask
			// edits take effect without a daemon restart.
			log.Printf("[integrations-watch] Integrations config changed: %s", event.Path)
			if s.relayDispatch != nil {
				s.relayDispatch.Reload()
			}
		}
	}
}

// handleTaskChanged reacts to a task YAML file changing.
// If the task status is "done" and the agent is working on that task, stop the agent.
func (s *Server) handleTaskChanged(event watcher.Event) {
	projectPath := s.projectPathForID(event.ProjectID)
	config.ProjectLogf(event.ProjectID, "[task-watch] Event for task #%04d (path: %s)", event.TaskNumber, projectPath)

	t, err := config.LoadTask(projectPath, event.TaskNumber)
	if err != nil {
		config.ProjectLogf(event.ProjectID, "[task-watch] Failed to load task #%04d: %v", event.TaskNumber, err)
		return
	}
	if t == nil {
		config.ProjectLogf(event.ProjectID, "[task-watch] Task #%04d not found (nil)", event.TaskNumber)
		return
	}

	config.ProjectLogf(event.ProjectID, "[task-watch] Task #%04d status: %s", event.TaskNumber, t.Status)
	if t.Status != models.TaskStatusDone {
		return
	}

	// Stamp completed_at on the first observed done transition. Agents are
	// told never to write timestamps themselves, and the UpdateTask RPC
	// doesn't stamp it either — only BulkUpdateStatus did. Without this
	// stamp every agent-completed task is invisible to the insights rollups
	// and the metrics duration capture, which both key on completed_at.
	// The re-save fires one more watcher event; that pass sees completed_at
	// already set (firstDone=false) so nothing double-emits.
	firstDone := t.CompletedAt == nil
	if firstDone {
		now := time.Now().UTC()
		t.CompletedAt = &now
		t.UpdatedAt = now
		if err := config.SaveTask(projectPath, t); err != nil {
			config.ProjectLogf(event.ProjectID, "[task-watch] Failed to stamp completed_at on task #%04d: %v", event.TaskNumber, err)
		}
	}

	// Emit TASK_FAILED before stopping the agent. The emit is gated on
	// success=false inside emitTaskFailed, and on firstDone here so the
	// watcher event fired by our own completed_at re-save can't notify a
	// second time.
	if firstDone {
		projectName := s.projectNameForID(event.ProjectID)
		emitTaskFailed(s.notifyBus, event.ProjectID, projectPath, projectName, t)
	}

	// v6.0 Ember per-task metrics capture. Non-blocking and best-effort:
	// the goroutine waits briefly for the session log to land, runs the
	// per-backend parser, and persists `<n>.metrics.yaml`. Parser failure
	// degrades to duration-only metrics with a WARN log line.
	go metrics.CaptureFromTask(projectPath, event.ProjectID, t)

	// Use StopAgentForTask to atomically verify the agent is still working on
	// this specific task before stopping. Run in a goroutine to avoid blocking
	// the event processing loop — StopAgent can take up to 5+ seconds.
	config.ProjectLogf(event.ProjectID, "Task #%04d marked done — stopping agent", event.TaskNumber)
	go func() {
		// Checks may have sent the task back already; the agent repairing it
		// is not the one that was done.
		if now, err := config.LoadTask(projectPath, event.TaskNumber); err == nil && now != nil && now.Status != models.TaskStatusDone {
			return
		}
		if err := s.agentManager.StopAgentForTask(event.ProjectID, event.TaskNumber); err != nil {
			config.ProjectLogf(event.ProjectID, "[task-watch] Stop skipped for task #%04d: %v", event.TaskNumber, err)
		}
	}()
}

// handlePhaseEnded reacts to a wildfire phase signal file being created.
// Deletes the signal file and stops the agent to trigger the next phase.
func (s *Server) handlePhaseEnded(event watcher.Event, expectedPhase agent.WildfirePhase) {
	projectPath := s.projectPathForID(event.ProjectID)
	config.ProjectLogf(event.ProjectID, "[phase-watch] %s signal detected", expectedPhase)

	running, ok := s.agentManager.GetAgent(event.ProjectID)
	if !ok {
		config.ProjectLogf(event.ProjectID, "[phase-watch] No agent running")
		// Still delete the signal file
		_ = os.Remove(event.Path)
		return
	}

	if running.Mode != agent.ModeWildfire {
		config.ProjectLogf(event.ProjectID, "[phase-watch] Agent not in wildfire mode (mode: %s)", running.Mode)
		_ = os.Remove(event.Path)
		return
	}

	if running.WildfirePhase != expectedPhase {
		config.ProjectLogf(event.ProjectID, "[phase-watch] Agent in phase %s, not %s", running.WildfirePhase, expectedPhase)
		_ = os.Remove(event.Path)
		return
	}

	// Delete the signal file before stopping
	if err := os.Remove(event.Path); err != nil {
		config.ProjectLogf(event.ProjectID, "[phase-watch] Failed to delete signal file %s: %v", event.Path, err)
	} else {
		config.ProjectLogf(event.ProjectID, "[phase-watch] Deleted signal file: %s", event.Path)
	}

	// Run StopAgent in a goroutine to avoid blocking the event processing loop.
	config.ProjectLogf(event.ProjectID, "Wildfire %s phase ended — stopping agent", expectedPhase)
	go func() {
		if err := s.agentManager.StopAgent(event.ProjectID); err != nil {
			config.ProjectLogf(event.ProjectID, "Failed to stop agent after phase end: %v", err)
		}
	}()
	_ = projectPath // used for logging context
}

// handleGenerateModeEnded reacts to a generate mode signal file being created.
// Deletes the signal file and stops the agent (no chaining - single-shot command).
func (s *Server) handleGenerateModeEnded(event watcher.Event, expectedMode agent.Mode) {
	config.ProjectLogf(event.ProjectID, "[generate-watch] %s signal detected", expectedMode)

	running, ok := s.agentManager.GetAgent(event.ProjectID)
	if !ok {
		config.ProjectLogf(event.ProjectID, "[generate-watch] No agent running")
		_ = os.Remove(event.Path)
		return
	}

	if running.Mode != expectedMode {
		config.ProjectLogf(event.ProjectID, "[generate-watch] Agent not in %s mode (mode: %s)", expectedMode, running.Mode)
		_ = os.Remove(event.Path)
		return
	}

	// Delete the signal file before stopping
	if err := os.Remove(event.Path); err != nil {
		config.ProjectLogf(event.ProjectID, "[generate-watch] Failed to delete signal file %s: %v", event.Path, err)
	} else {
		config.ProjectLogf(event.ProjectID, "[generate-watch] Deleted signal file: %s", event.Path)
	}

	// Run StopAgent in a goroutine to avoid blocking the event processing loop.
	config.ProjectLogf(event.ProjectID, "%s complete — stopping agent", expectedMode)
	go func() {
		if err := s.agentManager.StopAgent(event.ProjectID); err != nil {
			config.ProjectLogf(event.ProjectID, "Failed to stop agent after %s: %v", expectedMode, err)
		}
	}()
}

// handleRetrofitDone reacts to a retrofit-definition session signalling
// completion (retrofit_done.yaml created). Advances the project's
// last-retrofit watermark to the highest done task number — so the next
// retrofit only folds newer tasks and the confirm-gated archive knows the
// folded window — then stops the agent (single-shot, no chaining).
// Archiving itself is NEVER done here: it requires explicit user
// confirmation from a surface.
func (s *Server) handleRetrofitDone(event watcher.Event) {
	config.ProjectLogf(event.ProjectID, "[retrofit-watch] retrofit-definition signal detected")

	running, ok := s.agentManager.GetAgent(event.ProjectID)
	if !ok {
		config.ProjectLogf(event.ProjectID, "[retrofit-watch] No agent running")
		_ = os.Remove(event.Path)
		return
	}

	if running.Mode != agent.ModeRetrofitDefinition {
		config.ProjectLogf(event.ProjectID, "[retrofit-watch] Agent not in retrofit-definition mode (mode: %s)", running.Mode)
		_ = os.Remove(event.Path)
		return
	}

	// Delete the signal file before stopping
	if err := os.Remove(event.Path); err != nil {
		config.ProjectLogf(event.ProjectID, "[retrofit-watch] Failed to delete signal file %s: %v", event.Path, err)
	} else {
		config.ProjectLogf(event.ProjectID, "[retrofit-watch] Deleted signal file: %s", event.Path)
	}

	// Advance the watermark before stopping the agent, so any surface that
	// reacts to the session ending already sees the new boundary when it
	// asks for archive candidates.
	if projectPath := s.projectPathForID(event.ProjectID); projectPath != "" {
		if watermark, err := task.NewManager().AdvanceRetrofitWatermark(projectPath); err != nil {
			config.ProjectLogf(event.ProjectID, "[retrofit-watch] Failed to advance retrofit watermark: %v", err)
		} else {
			config.ProjectLogf(event.ProjectID, "[retrofit-watch] Retrofit watermark advanced to #%04d", watermark)
		}
	}

	config.ProjectLogf(event.ProjectID, "retrofit-definition complete — stopping agent")
	go func() {
		if err := s.agentManager.StopAgent(event.ProjectID); err != nil {
			config.ProjectLogf(event.ProjectID, "Failed to stop agent after retrofit-definition: %v", err)
		}
	}()
}

// projectPathForID resolves a project ID to its filesystem path.
func (s *Server) projectPathForID(projectID string) string {
	index, err := config.LoadProjectsIndex()
	if err != nil {
		return ""
	}
	entry := index.FindProject(projectID)
	if entry == nil {
		return ""
	}
	return entry.Path
}

// projectNameForID resolves a project ID to its display name. Returns the
// empty string if the project isn't registered or the index can't be loaded.
func (s *Server) projectNameForID(projectID string) string {
	index, err := config.LoadProjectsIndex()
	if err != nil {
		return ""
	}
	entry := index.FindProject(projectID)
	if entry == nil {
		return ""
	}
	return entry.Name
}

// TrayState adapts a Server to the tray.DaemonState interface.
type TrayState struct {
	srv *Server
}

// NewTrayState creates a TrayState for the given server.
func NewTrayState(srv *Server) *TrayState {
	return &TrayState{srv: srv}
}

// Port returns the port the server is listening on.
func (t *TrayState) Port() int {
	return t.srv.Port()
}

// ProjectCount returns the number of registered projects.
func (t *TrayState) ProjectCount() int {
	index, err := config.LoadProjectsIndex()
	if err != nil {
		return 0
	}
	return len(index.Projects)
}

// ActiveAgents returns information about all currently running agents.
func (t *TrayState) ActiveAgents() []tray.AgentInfo {
	running := t.srv.agentManager.ListAgents()
	agents := make([]tray.AgentInfo, 0, len(running))
	for _, a := range running {
		agents = append(agents, tray.AgentInfo{
			ProjectID:    a.ProjectID,
			ProjectName:  a.ProjectName,
			ProjectColor: a.ProjectColor,
			Mode:         string(a.Mode),
			TaskNumber:   a.TaskNumber,
			TaskTitle:    a.TaskTitle,
		})
	}
	return agents
}

// StopAgent stops the agent for the given project.
func (t *TrayState) StopAgent(projectID string) {
	// v11 — a project can run several agents; the tray stops them all.
	if err := t.srv.agentManager.StopProjectByUser(projectID); err != nil {
		config.ProjectLogf(projectID, "Failed to stop agent from tray: %v", err)
	}
}

// UpdateAvailable returns whether an update is available and the version.
func (t *TrayState) UpdateAvailable() (available bool, version string) {
	available, version, _ = t.srv.GetUpdateState()
	return available, version
}

// Projects returns information about all registered projects.
func (t *TrayState) Projects() []tray.ProjectInfo {
	index, err := config.LoadProjectsIndex()
	if err != nil {
		return nil
	}
	running := t.srv.agentManager.ListAgents()
	agentSet := make(map[string]struct{}, len(running))
	for _, a := range running {
		agentSet[a.ProjectID] = struct{}{}
	}

	projects := make([]tray.ProjectInfo, 0, len(index.Projects))
	for _, entry := range index.Projects {
		_, hasAgent := agentSet[entry.ProjectID]
		proj, err := config.LoadProject(entry.Path)
		projectColor := ""
		if err == nil && proj != nil {
			projectColor = proj.Color
		}
		projects = append(projects, tray.ProjectInfo{
			ProjectID:    entry.ProjectID,
			ProjectName:  entry.Name,
			ProjectColor: projectColor,
			HasAgent:     hasAgent,
		})
	}
	return projects
}

// StartAgent starts an agent for the given project with the specified mode.
func (t *TrayState) StartAgent(projectID, mode string) {
	// Delegate to the agentService's StartAgent via a synthetic request
	svc := &agentService{manager: t.srv.agentManager, watcher: t.srv.watcher}
	_, err := svc.StartAgent(context.Background(), &pb.StartAgentRequest{
		ProjectId: projectID,
		Mode:      mode,
		Meta:      &pb.RequestMeta{Origin: "tray"},
	})
	if err != nil {
		config.ProjectLogf(projectID, "Failed to start agent from tray: %v", err)
	}
}

// StopRequested is closed when the daemon has been asked to shut down. A
// signal to itself would not do: Windows has none.
func (s *Server) StopRequested() <-chan struct{} { return s.stopRequested }

func (s *Server) requestStop() { s.stopOnce.Do(func() { close(s.stopRequested) }) }

// RequestShutdown triggers a graceful shutdown.
// It is the tray's "Quit Watchfire": deliberate, so nothing resumes afterwards.
func (t *TrayState) RequestShutdown() {
	t.srv.agentManager.MarkQuit()
	t.srv.requestStop()
}

// FailedTaskCounts returns a per-project count of done-and-failed tasks.
// Used by the tray's "Needs attention" section.
func (t *TrayState) FailedTaskCounts() map[string]int {
	index, err := config.LoadProjectsIndex()
	if err != nil {
		return nil
	}
	counts := make(map[string]int, len(index.Projects))
	for _, entry := range index.Projects {
		tasks, err := t.srv.taskManager.ListTasks(entry.Path, task.ListOptions{})
		if err != nil {
			continue
		}
		n := 0
		for _, ts := range tasks {
			if ts.Status == models.TaskStatusDone && ts.Success != nil && !*ts.Success {
				n++
			}
		}
		if n > 0 {
			counts[entry.ProjectID] = n
		}
	}
	return counts
}

// LogsDir returns the absolute path to the global logs directory.
func (t *TrayState) LogsDir() string {
	dir, err := config.GlobalLogsDir()
	if err != nil {
		return ""
	}
	return dir
}

// DigestsDir returns the absolute path to the global digests directory
// (~/.watchfire/digests/). Used by the tray's Notifications submenu to
// surface the most recent weekly digest as the topmost row.
func (t *TrayState) DigestsDir() string {
	dir, err := config.GlobalDigestsDir()
	if err != nil {
		return ""
	}
	return dir
}
