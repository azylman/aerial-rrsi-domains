package chaos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
)

type fakeProc struct {
	stopFn func(context.Context) error
	killFn func() error
}

func (f *fakeProc) Stop(ctx context.Context) error {
	if f.stopFn != nil {
		return f.stopFn(ctx)
	}
	return nil
}

func (f *fakeProc) Kill() error {
	if f.killFn != nil {
		return f.killFn()
	}
	return nil
}

type fakeJob struct {
	jobID   string
	payload map[string]any
}

type fakeSieveSystem struct {
	mu       sync.Mutex
	seen     map[string]bool
	statuses map[string]string
	queue    chan fakeJob

	apiSrv *httptest.Server
	client *http.Client

	buildErr       error
	startAPIErr    error
	startWorkerErr error
	restateErr     error
	jsErr          error
	raceErr        error

	restateDeployments int
	jsAudit            JetStreamAudit
	workerSeq          int
	workers            map[int]context.CancelFunc
	workerWG           sync.WaitGroup
}

func newFakeSieveSystem(t *testing.T) *fakeSieveSystem {
	t.Helper()
	s := &fakeSieveSystem{
		seen:     make(map[string]bool),
		statuses: make(map[string]string),
		queue:    make(chan fakeJob, 512),
		workers:  make(map[int]context.CancelFunc),
		jsAudit: JetStreamAudit{
			ActiveStreams:    1,
			DurablePullCount: 1,
			TotalAckPending:  0,
			TotalNumPending:  0,
		},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /v1/jobs", s.handleSubmit)
	mux.HandleFunc("GET /v1/jobs/{job_id}", s.handleGetStatus)
	s.apiSrv = httptest.NewServer(mux)
	s.client = s.apiSrv.Client()
	t.Cleanup(s.apiSrv.Close)
	return s
}

func (s *fakeSieveSystem) handleGetStatus(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("job_id")
	s.mu.Lock()
	st, ok := s.statuses[jobID]
	s.mu.Unlock()
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(jobStatusResp{JobID: jobID, Status: st})
}

func (s *fakeSieveSystem) handleSubmit(w http.ResponseWriter, r *http.Request) {
	var req jobSubmission
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.JobID == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	dup := s.seen[req.JobID]
	st := s.statuses[req.JobID]
	if !dup {
		s.seen[req.JobID] = true
	}
	s.mu.Unlock()

	// Enqueue new jobs, or re-enqueue already-terminal jobs so worker idempotency is exercised.
	if !dup || st == "completed" || st == "failed" {
		s.queue <- fakeJob{jobID: req.JobID, payload: req.Payload}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]string{"job_id": req.JobID})
}

func (s *fakeSieveSystem) BuildBinaries(_ context.Context, _ string) (string, string, func(), error) {
	if s.buildErr != nil {
		return "", "", nil, s.buildErr
	}
	return "/fake/api", "/fake/worker", func() {}, nil
}

func (s *fakeSieveSystem) StartAPI(_ context.Context, _ SuiteConfig, _ string) (string, ProcessHandle, error) {
	if s.startAPIErr != nil {
		return "", nil, s.startAPIErr
	}
	return s.apiSrv.URL, &fakeProc{}, nil
}

func (s *fakeSieveSystem) StartWorker(ctx context.Context, _ SuiteConfig, _, processorURL string) (ProcessHandle, error) {
	if s.startWorkerErr != nil {
		return nil, s.startWorkerErr
	}
	s.mu.Lock()
	s.workerSeq++
	id := s.workerSeq
	wCtx, wCancel := context.WithCancel(context.WithoutCancel(ctx))
	s.workers[id] = wCancel
	s.mu.Unlock()

	stopCh := make(chan struct{})
	killCh := make(chan struct{})
	doneCh := make(chan struct{})
	var stopOnce, killOnce sync.Once

	s.workerWG.Go(func() {
		defer close(doneCh)
		var inFlight sync.WaitGroup
		sem := make(chan struct{}, 8)
		for {
			select {
			case <-stopCh:
				inFlight.Wait()
				return
			case <-killCh:
				wCancel()
				inFlight.Wait()
				return
			case <-wCtx.Done():
				inFlight.Wait()
				return
			case job := <-s.queue:
				sem <- struct{}{}
				j := job
				inFlight.Go(func() {
					defer func() { <-sem }()
					s.processJob(wCtx, processorURL, j)
				})
				runtime.Gosched()
			}
		}
	})

	return &fakeProc{
		stopFn: func(_ context.Context) error {
			stopOnce.Do(func() { close(stopCh) })
			<-doneCh
			return nil
		},
		killFn: func() error {
			killOnce.Do(func() { close(killCh) })
			<-doneCh
			return nil
		},
	}, nil
}

func (s *fakeSieveSystem) processJob(ctx context.Context, processorURL string, j fakeJob) {
	s.mu.Lock()
	if st := s.statuses[j.jobID]; st == "completed" || st == "failed" {
		s.mu.Unlock()
		return
	}
	s.statuses[j.jobID] = "processing"
	s.mu.Unlock()

	for {
		body, err := json.Marshal(map[string]any{
			"job_id":  j.jobID,
			"payload": j.payload,
		})
		if err != nil {
			return
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, processorURL+"/process", bytes.NewReader(body))
		if err != nil {
			s.queue <- j
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", j.jobID)
		resp, err := s.client.Do(req)
		if err != nil {
			s.queue <- j
			return
		}
		code := resp.StatusCode
		retryAfter := resp.Header.Get("Retry-After")
		_ = resp.Body.Close()

		switch {
		case code >= 200 && code < 300:
			s.mu.Lock()
			s.statuses[j.jobID] = "completed"
			s.mu.Unlock()
			return
		case code >= 400 && code < 500 && code != http.StatusTooManyRequests:
			s.mu.Lock()
			s.statuses[j.jobID] = "failed"
			s.mu.Unlock()
			return
		default:
			delay := 10 * time.Millisecond
			if code == http.StatusTooManyRequests {
				if secs, parseErr := strconv.Atoi(retryAfter); parseErr == nil && secs > 0 {
					delay = time.Duration(secs) * time.Second
				}
			}
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				s.queue <- j
				return
			}
		}
	}
}

func (s *fakeSieveSystem) ListRestateDeployments(_ context.Context, _ string) (int, error) {
	if s.restateErr != nil {
		return 0, s.restateErr
	}
	return s.restateDeployments, nil
}

func (s *fakeSieveSystem) InspectJetStream(_ context.Context, _ string) (JetStreamAudit, error) {
	if s.jsErr != nil {
		return JetStreamAudit{}, s.jsErr
	}
	return s.jsAudit, nil
}

func (s *fakeSieveSystem) RunRaceTests(_ context.Context, _ string) error {
	return s.raceErr
}

func testDeps(ops RuntimeOps) *suiteDeps {
	return &suiteDeps{
		ops:                 ops,
		pollInterval:        10 * time.Millisecond,
		convergeTimeout:     5 * time.Second,
		holdDuration:        40 * time.Millisecond,
		drainTimeout:        2 * time.Second,
		settleWait:          20 * time.Millisecond,
		backpressureLatency: 10 * time.Millisecond,
		retryAfterTolerance: 300 * time.Millisecond,
		w3JobCount:          40,
		w4JobCount:          12,
	}
}

func TestRunSuite_AllPass(t *testing.T) {
	t.Parallel()
	sys := newFakeSieveSystem(t)
	cfg := SuiteConfig{
		WorkspaceDir:      "/tmp/ws",
		DatabaseURL:       "postgres://test",
		NATSURL:           "nats://test:4222",
		RestateIngressURL: "http://127.0.0.1:8080",
		RestateAdminURL:   "http://127.0.0.1:9070",
		AdvertiseHost:     "127.0.0.1",
		deps:              testDeps(sys),
	}

	report := RunSuite(t.Context(), cfg)
	require.True(t, report.Passed, "report=%+v", report)
	require.Equal(t, 10, report.PassedCount)
	require.Equal(t, 0, report.FailedCount)
	require.Contains(t, FormatSummary(report), "spec=spec-09-work-queue passed=true (10/10)")
}

func TestRunSuite_SetupFailures(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		buildErr error
		apiErr   error
		wErr     error
		wantMsg  string
	}{
		{name: "build_fail", buildErr: errors.New("compile boom"), wantMsg: "build binaries"},
		{name: "api_fail", apiErr: errors.New("api boom"), wantMsg: "start api"},
		{name: "worker_fail", wErr: errors.New("worker boom"), wantMsg: "start worker-1"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sys := newFakeSieveSystem(t)
			sys.buildErr = tc.buildErr
			sys.startAPIErr = tc.apiErr
			sys.startWorkerErr = tc.wErr
			cfg := SuiteConfig{
				WorkspaceDir: "/tmp/ws",
				DatabaseURL:  "postgres://test",
				NATSURL:      "nats://test:4222",
				deps:         testDeps(sys),
			}
			rep := RunSuite(t.Context(), cfg)
			require.False(t, rep.Passed)
			require.Equal(t, 1, rep.FailedCount)
			require.Equal(t, "SETUP", rep.Scenarios[0].ID)
			require.Contains(t, rep.Scenarios[0].Detail, tc.wantMsg)
		})
	}
}

func TestRunSuite_W9ArchitectureGate(t *testing.T) {
	t.Parallel()

	t.Run("passes_pure_jetstream_gate", func(t *testing.T) {
		t.Parallel()
		sys := newFakeSieveSystem(t)
		h := &harness{
			cfg: SuiteConfig{
				RestateAdminURL: "http://127.0.0.1:9070",
				NATSURL:         "nats://127.0.0.1:4222",
				DatabaseURL:     "postgres://test",
			},
			deps:      testDeps(sys),
			apiBin:    "/fake/api",
			workerBin: "/fake/worker",
		}
		detail, err := h.runW9(t.Context())
		require.NoError(t, err)
		require.Contains(t, detail, "restate_deployments=0")
		require.Contains(t, detail, "jetstream_streams=1")
		require.Contains(t, detail, "durable_pull_consumers=1")
		require.Contains(t, detail, "binaries=api,worker")
	})

	cases := []struct {
		name        string
		deployments int
		restateErr  error
		jsAudit     JetStreamAudit
		jsErr       error
		wantErr     string
	}{
		{
			name:        "restate_deployment_present",
			deployments: 1,
			jsAudit:     JetStreamAudit{ActiveStreams: 1, DurablePullCount: 1},
			wantErr:     "expected 0 Restate deployments",
		},
		{
			name:       "restate_admin_error",
			restateErr: errors.New("admin unreachable"),
			jsAudit:    JetStreamAudit{ActiveStreams: 1, DurablePullCount: 1},
			wantErr:    "list restate deployments",
		},
		{
			name:    "no_active_jetstream_streams",
			jsAudit: JetStreamAudit{ActiveStreams: 0, DurablePullCount: 1},
			wantErr: "expected >= 1 active NATS JetStream stream",
		},
		{
			name:    "no_durable_pull_consumer",
			jsAudit: JetStreamAudit{ActiveStreams: 1, DurablePullCount: 0},
			wantErr: "expected >= 1 active NATS JetStream durable pull consumer",
		},
		{
			name:    "jetstream_inspect_error",
			jsErr:   errors.New("nats unreachable"),
			wantErr: "inspect jetstream",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sys := newFakeSieveSystem(t)
			sys.restateDeployments = tc.deployments
			sys.restateErr = tc.restateErr
			sys.jsAudit = tc.jsAudit
			sys.jsErr = tc.jsErr
			h := &harness{
				cfg: SuiteConfig{
					RestateAdminURL: "http://127.0.0.1:9070",
					NATSURL:         "nats://127.0.0.1:4222",
					DatabaseURL:     "postgres://test",
				},
				deps:      testDeps(sys),
				apiBin:    "/fake/api",
				workerBin: "/fake/worker",
			}
			_, err := h.runW9(t.Context())
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestVerifyRetryAfter(t *testing.T) {
	t.Parallel()
	now := time.Now()
	okCalls := []ProcessorCall{
		{StatusCode: http.StatusTooManyRequests, RetryAfterSecs: 2, At: now},
		{StatusCode: http.StatusOK, At: now.Add(1800 * time.Millisecond)},
	}
	require.NoError(t, verifyRetryAfter(okCalls, 300*time.Millisecond))

	tooFast := []ProcessorCall{
		{StatusCode: http.StatusTooManyRequests, RetryAfterSecs: 2, At: now},
		{StatusCode: http.StatusOK, At: now.Add(500 * time.Millisecond)},
	}
	require.ErrorContains(t, verifyRetryAfter(tooFast, 300*time.Millisecond), "Retry-After=2s")
}

func TestRealRuntimeOps_Restate(t *testing.T) {
	t.Parallel()

	ops := newRealRuntimeOps()

	restateSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/deployments" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"deployments":[]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(restateSrv.Close)

	count, err := ops.ListRestateDeployments(t.Context(), restateSrv.URL)
	require.NoError(t, err)
	require.Equal(t, 0, count)

	badRestate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(badRestate.Close)
	_, err = ops.ListRestateDeployments(t.Context(), badRestate.URL)
	require.ErrorContains(t, err, "status 500")
}

func TestRealRuntimeOps_InspectJetStream(t *testing.T) {
	t.Parallel()

	ns, err := natsserver.NewServer(&natsserver.Options{
		Host:      "127.0.0.1",
		Port:      -1,
		JetStream: true,
		StoreDir:  t.TempDir(),
	})
	require.NoError(t, err)
	go ns.Start()
	require.True(t, ns.ReadyForConnections(5*time.Second))
	t.Cleanup(ns.Shutdown)

	nc, err := nats.Connect(ns.ClientURL())
	require.NoError(t, err)
	t.Cleanup(nc.Close)

	js, err := jetstream.New(nc)
	require.NoError(t, err)

	stream, err := js.CreateStream(t.Context(), jetstream.StreamConfig{
		Name:     "TEST_JOBS",
		Subjects: []string{"test.jobs.>"},
	})
	require.NoError(t, err)

	cons, err := stream.CreateOrUpdateConsumer(t.Context(), jetstream.ConsumerConfig{
		Durable:   "test-workers",
		AckPolicy: jetstream.AckExplicitPolicy,
	})
	require.NoError(t, err)

	_, err = js.Publish(t.Context(), "test.jobs.1", []byte(`{"job_id":"j1"}`))
	require.NoError(t, err)

	batch, err := cons.Fetch(1, jetstream.FetchMaxWait(2*time.Second))
	require.NoError(t, err)
	for msg := range batch.Messages() {
		require.NoError(t, msg.Ack())
	}

	ops := newRealRuntimeOps()
	audit, err := ops.InspectJetStream(t.Context(), ns.ClientURL())
	require.NoError(t, err)
	require.Equal(t, 1, audit.ActiveStreams)
	require.Equal(t, 1, audit.DurablePullCount)
	require.Equal(t, 0, audit.TotalAckPending)

	_, err = ops.InspectJetStream(t.Context(), "nats://127.0.0.1:1")
	require.Error(t, err)
}

func TestRealRuntimeOps_BuildStartAndDistractorEnv(t *testing.T) {
	t.Parallel()
	var capturedEnv []string
	ops := newRealRuntimeOps()
	ops.runCmd = func(_ context.Context, _, name string, args ...string) ([]byte, error) {
		if name == "go" && len(args) > 0 && args[0] == "test" {
			return []byte("ok"), nil
		}
		return []byte("built"), nil
	}
	ops.startProc = func(_ context.Context, _, _ string, env []string) (ProcessHandle, error) {
		capturedEnv = env
		return &fakeProc{}, nil
	}

	apiBin, workerBin, cleanup, err := ops.BuildBinaries(t.Context(), "/tmp/ws")
	require.NoError(t, err)
	require.NotEmpty(t, apiBin)
	require.NotEmpty(t, workerBin)
	cleanup()

	cfg := SuiteConfig{
		WorkspaceDir:      "/tmp/ws",
		DatabaseURL:       "postgres://db",
		NATSURL:           "nats://nats:4222",
		RestateIngressURL: "http://127.0.0.1:8080",
		RestateAdminURL:   "http://127.0.0.1:9070",
		AdvertiseHost:     "127.0.0.1",
	}
	_, err = ops.StartWorker(t.Context(), cfg, workerBin, "http://127.0.0.1:9999")
	require.NoError(t, err)

	joined := strings.Join(capturedEnv, "\n")
	require.Contains(t, joined, "RESTATE_INGRESS_URL=http://127.0.0.1:8080")
	require.Contains(t, joined, "RESTATE_ADMIN_URL=http://127.0.0.1:9070")
	require.Contains(t, joined, "RESTATE_PORT=")
	require.Contains(t, joined, "RESTATE_ADVERTISE_URL=http://127.0.0.1:")
	require.Contains(t, joined, "PROCESSOR_URL=http://127.0.0.1:9999")

	require.NoError(t, ops.RunRaceTests(t.Context(), "/tmp/ws"))
}

func TestOSProcessHandle(t *testing.T) {
	t.Parallel()
	done := make(chan struct{})
	close(done)
	h := &osProcessHandle{
		signal: func(os.Signal) error { return nil },
		kill:   func() error { return nil },
		done:   done,
	}
	require.NoError(t, h.Stop(t.Context()))
	require.NoError(t, h.Kill())

	_, err := startOSProcess(exec.Command("/nonexistent-sieve-binary-xyz"))
	require.Error(t, err)
}

func TestSuiteLifecycleHelpers(t *testing.T) {
	t.Parallel()

	procSrv := NewMockProcessorServer()
	apiStopped := false
	cleaned := false
	h := &harness{
		deps:          testDeps(nil),
		proc:          procSrv,
		worker1Proc:   nil,
		worker2Proc:   &fakeProc{stopFn: func(context.Context) error { return errors.New("stop err") }},
		apiProc:       &fakeProc{stopFn: func(context.Context) error { apiStopped = true; return nil }},
		cleanupBinDir: func() { cleaned = true },
	}
	h.close(t.Context())
	require.True(t, apiStopped)
	require.True(t, cleaned)

	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	require.Error(t, sleepCtx(canceledCtx, time.Second))
	require.NoError(t, sleepCtx(t.Context(), 0))
	require.Error(t, waitForSignal(canceledCtx, make(chan struct{}), time.Second, "timeout"))
	require.ErrorContains(t, waitForSignal(t.Context(), make(chan struct{}), 10*time.Millisecond, "timed out"), "timed out")

	require.False(t, h.waitUntil(canceledCtx, time.Second, func() bool { return false }))
	require.False(t, h.waitUntil(t.Context(), 15*time.Millisecond, func() bool { return false }))
}

func TestRealRuntimeOps_StartAPIAndErrors(t *testing.T) {
	t.Parallel()

	ops := newRealRuntimeOps()
	ops.healthTimeout = 40 * time.Millisecond
	ops.healthInterval = 10 * time.Millisecond
	ops.startProc = func(_ context.Context, _, _ string, _ []string) (ProcessHandle, error) {
		return &fakeProc{}, nil
	}
	cfg := SuiteConfig{WorkspaceDir: "/tmp/ws", DatabaseURL: "postgres://db", NATSURL: "nats://nats:4222"}
	_, _, err := ops.StartAPI(t.Context(), cfg, "/fake/api")
	require.ErrorContains(t, err, "/healthz timed out")

	cCtx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err = ops.StartAPI(cCtx, cfg, "/fake/api")
	require.Error(t, err)

	ops.startProc = func(_ context.Context, _, _ string, _ []string) (ProcessHandle, error) {
		return nil, errors.New("spawn failed")
	}
	_, _, err = ops.StartAPI(t.Context(), cfg, "/fake/api")
	require.ErrorContains(t, err, "spawn failed")

	ops.runCmd = func(_ context.Context, _, _ string, _ ...string) ([]byte, error) {
		return []byte("compile err"), errors.New("exit 1")
	}
	_, _, _, err = ops.BuildBinaries(t.Context(), "/tmp/ws")
	require.ErrorContains(t, err, "build ./cmd/api")
	require.ErrorContains(t, ops.RunRaceTests(t.Context(), "/tmp/ws"), "go test -race")

	_, err = ops.ListRestateDeployments(t.Context(), "://bad-url")
	require.Error(t, err)
	_, err = ops.ListRestateDeployments(t.Context(), "http://127.0.0.1:1")
	require.Error(t, err)

	badJSONSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("{bad-json"))
	}))
	t.Cleanup(badJSONSrv.Close)
	_, err = ops.ListRestateDeployments(t.Context(), badJSONSrv.URL)
	require.ErrorContains(t, err, "decode")
}

func TestOSProcessHandle_ErrorPaths(t *testing.T) {
	t.Parallel()
	done := make(chan struct{})
	h := &osProcessHandle{
		signal: func(os.Signal) error { return errors.New("sig err") },
		kill:   func() error { return errors.New("kill err") },
		done:   done,
	}
	require.ErrorContains(t, h.Stop(t.Context()), "sig err")
	require.ErrorContains(t, h.Kill(), "kill err")

	killed := false
	h2 := &osProcessHandle{
		signal: func(os.Signal) error { return nil },
		kill:   func() error { killed = true; close(done); return nil },
		done:   done,
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, h2.Stop(ctx), context.DeadlineExceeded)
	require.True(t, killed)
	select {
	case <-done:
	default:
		require.Fail(t, "expected done channel to be closed after timeout kill")
	}
}

func TestRunSuite_ScenarioFailurePaths(t *testing.T) {
	t.Parallel()
	sys := newFakeSieveSystem(t)
	sys.raceErr = errors.New("race detected")
	sys.restateDeployments = 1

	cfg := SuiteConfig{
		WorkspaceDir:    "/tmp/ws",
		DatabaseURL:     "postgres://test",
		NATSURL:         "nats://test:4222",
		RestateAdminURL: "http://127.0.0.1:9070",
		deps:            testDeps(sys),
	}
	rep := RunSuite(t.Context(), cfg)
	require.False(t, rep.Passed)
	require.Equal(t, 2, rep.FailedCount)
	require.Equal(t, 8, rep.PassedCount)
}

func TestScenarios_APIStatusErrors(t *testing.T) {
	t.Parallel()

	errAPISrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(errAPISrv.Close)

	sys := newFakeSieveSystem(t)
	procSrv := NewMockProcessorServer()
	t.Cleanup(procSrv.Close)

	h := &harness{
		cfg:         SuiteConfig{NATSURL: "nats://test:4222"},
		deps:        testDeps(sys),
		proc:        procSrv,
		client:      errAPISrv.Client(),
		apiURL:      errAPISrv.URL,
		worker1Proc: &fakeProc{},
		worker2Proc: &fakeProc{},
	}

	_, err := h.runW1(t.Context())
	require.ErrorContains(t, err, "want 400")
	_, err = h.runW2(t.Context())
	require.ErrorContains(t, err, "want 202")
	_, err = h.runW3(t.Context())
	require.ErrorContains(t, err, "want 202")
	_, err = h.runW4(t.Context())
	require.ErrorContains(t, err, "want 202")
	_, err = h.runW5(t.Context())
	require.ErrorContains(t, err, "want 202")
	_, err = h.runW6(t.Context())
	require.ErrorContains(t, err, "want 202")
	_, err = h.runW7(t.Context())
	require.ErrorContains(t, err, "want 202")
	_, err = h.runW8(t.Context())
	require.ErrorContains(t, err, "want 202")
	_, err = h.runW9(t.Context())
	require.ErrorContains(t, err, "expected both cmd/api and cmd/worker")
}

func TestStartHarness_Worker2Failure(t *testing.T) {
	t.Parallel()
	sys := newFakeSieveSystem(t)
	calls := 0
	ops := &worker2FailOps{fakeSieveSystem: sys, failOn: 2, calls: &calls}
	rep := RunSuite(t.Context(), SuiteConfig{
		WorkspaceDir: "/tmp/ws",
		DatabaseURL:  "postgres://test",
		NATSURL:      "nats://test:4222",
		deps:         testDeps(ops),
	})
	require.False(t, rep.Passed)
	require.Contains(t, rep.Scenarios[0].Detail, "start worker-2")
}

type worker2FailOps struct {
	*fakeSieveSystem

	failOn int
	calls  *int
}

func (w *worker2FailOps) StartWorker(ctx context.Context, cfg SuiteConfig, bin, processorURL string) (ProcessHandle, error) {
	*w.calls++
	if *w.calls == w.failOn {
		return nil, errors.New("worker-2 boom")
	}
	return w.fakeSieveSystem.StartWorker(ctx, cfg, bin, processorURL)
}

func TestScenarios_InvariantViolations(t *testing.T) {
	t.Parallel()

	stubMux := http.NewServeMux()
	stubMux.HandleFunc("POST /v1/jobs", func(w http.ResponseWriter, r *http.Request) {
		var req jobSubmission
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.JobID == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	stubMux.HandleFunc("GET /v1/jobs/{job_id}", func(w http.ResponseWriter, r *http.Request) {
		jobID := r.PathValue("job_id")
		if jobID == "w1-nonexistent" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(jobStatusResp{JobID: jobID, Status: "completed"})
	})
	stubAPI := httptest.NewServer(stubMux)
	t.Cleanup(stubAPI.Close)

	sys := newFakeSieveSystem(t)
	procSrv := NewMockProcessorServer()
	t.Cleanup(procSrv.Close)

	deps := testDeps(sys)
	deps.convergeTimeout = 40 * time.Millisecond
	deps.holdDuration = 10 * time.Millisecond

	h := &harness{
		cfg:         SuiteConfig{NATSURL: "nats://test:4222"},
		deps:        deps,
		proc:        procSrv,
		client:      stubAPI.Client(),
		apiURL:      stubAPI.URL,
		worker1Proc: &fakeProc{},
		worker2Proc: &fakeProc{},
	}

	deadH := &harness{
		cfg:    SuiteConfig{NATSURL: "nats://test:4222"},
		deps:   deps,
		proc:   procSrv,
		client: stubAPI.Client(),
		apiURL: "http://127.0.0.1:1",
	}
	_, err := deadH.runW1(t.Context())
	require.Error(t, err)
	require.Error(t, deadH.mustSubmitJob(t.Context(), jobSubmission{JobID: "j"}))

	// Convergence timeouts when no processor calls occur.
	_, err = h.runW1(t.Context())
	require.ErrorContains(t, err, "did not converge")
	_, err = h.runW2(t.Context())
	require.ErrorContains(t, err, "did not converge")
	_, err = h.runW3(t.Context())
	require.ErrorContains(t, err, "did not converge")
	_, err = h.runW4(t.Context())
	require.ErrorContains(t, err, "did not converge")
	_, err = h.runW5(t.Context())
	require.ErrorContains(t, err, "did not converge")
	_, err = h.runW6(t.Context())
	require.ErrorContains(t, err, "did not converge")

	// W1 wrong Idempotency-Key.
	procSrv.mu.Lock()
	for i := 1; i <= 5; i++ {
		procSrv.calls = append(procSrv.calls, ProcessorCall{
			JobID:          "w1-job-" + strconv.Itoa(i),
			StatusCode:     http.StatusOK,
			IdempotencyKey: "wrong",
		})
	}
	procSrv.mu.Unlock()
	_, err = h.runW1(t.Context())
	require.ErrorContains(t, err, "Idempotency-Key")

	// W2 duplicate execution (>1 call for w2-dup-1).
	procSrv.Reset()
	procSrv.mu.Lock()
	for i := 1; i <= 5; i++ {
		procSrv.calls = append(procSrv.calls, ProcessorCall{
			JobID:      "w2-dup-" + strconv.Itoa(i),
			StatusCode: http.StatusOK,
		})
	}
	procSrv.calls = append(procSrv.calls, ProcessorCall{JobID: "w2-dup-1", StatusCode: http.StatusOK})
	procSrv.mu.Unlock()
	_, err = h.runW2(t.Context())
	require.ErrorContains(t, err, "executed 2 times")

	// W3 unbalanced workers.
	procSrv.Reset()
	procSrv.mu.Lock()
	for i := 1; i <= deps.w3JobCount; i++ {
		procSrv.calls = append(procSrv.calls, ProcessorCall{
			WorkerID:   worker1ID,
			JobID:      "w3-job-" + strconv.Itoa(i),
			StatusCode: http.StatusOK,
		})
	}
	procSrv.mu.Unlock()
	_, err = h.runW3(t.Context())
	require.ErrorContains(t, err, "unbalanced competing consumers")

	// W4 peak in-flight == 0.
	procSrv.Reset()
	procSrv.mu.Lock()
	for i := 1; i <= 12; i++ {
		procSrv.calls = append(procSrv.calls, ProcessorCall{
			JobID:      "w4-job-" + strconv.Itoa(i),
			StatusCode: http.StatusOK,
		})
	}
	procSrv.mu.Unlock()
	_, err = h.runW4(t.Context())
	require.ErrorContains(t, err, "peak in-flight")
}

func TestScenarios_W5ToW8Violations(t *testing.T) {
	t.Parallel()
	stubAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(stubAPI.Close)

	sys := newFakeSieveSystem(t)
	procSrv := NewMockProcessorServer()
	t.Cleanup(procSrv.Close)

	deps := testDeps(sys)
	deps.convergeTimeout = 40 * time.Millisecond
	deps.holdDuration = 10 * time.Millisecond

	h := &harness{
		cfg:         SuiteConfig{NATSURL: "nats://test:4222"},
		deps:        deps,
		proc:        procSrv,
		client:      stubAPI.Client(),
		apiURL:      stubAPI.URL,
		worker1Proc: &fakeProc{},
		worker2Proc: &fakeProc{},
	}

	// W5 fail-fast violation on w5-400.
	procSrv.mu.Lock()
	procSrv.calls = append(procSrv.calls,
		ProcessorCall{JobID: "w5-400", StatusCode: http.StatusBadRequest},
		ProcessorCall{JobID: "w5-400", StatusCode: http.StatusBadRequest},
		ProcessorCall{JobID: "w5-422", StatusCode: http.StatusUnprocessableEntity},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusOK},
		ProcessorCall{JobID: "w5-429", StatusCode: http.StatusOK},
	)
	procSrv.mu.Unlock()
	_, err := h.runW5(t.Context())
	require.ErrorContains(t, err, "w5-400 attempted 2 times")

	// W5 fail-fast violation on w5-422.
	procSrv.Reset()
	procSrv.mu.Lock()
	procSrv.calls = append(procSrv.calls,
		ProcessorCall{JobID: "w5-400", StatusCode: http.StatusBadRequest},
		ProcessorCall{JobID: "w5-422", StatusCode: http.StatusUnprocessableEntity},
		ProcessorCall{JobID: "w5-422", StatusCode: http.StatusUnprocessableEntity},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusOK},
		ProcessorCall{JobID: "w5-429", StatusCode: http.StatusOK},
	)
	procSrv.mu.Unlock()
	_, err = h.runW5(t.Context())
	require.ErrorContains(t, err, "w5-422 attempted 2 times")

	// W5 w5-503 attempted < 3 times.
	procSrv.Reset()
	procSrv.mu.Lock()
	procSrv.calls = append(procSrv.calls,
		ProcessorCall{JobID: "w5-400", StatusCode: http.StatusBadRequest},
		ProcessorCall{JobID: "w5-422", StatusCode: http.StatusUnprocessableEntity},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusOK},
		ProcessorCall{JobID: "w5-429", StatusCode: http.StatusOK},
	)
	procSrv.mu.Unlock()
	_, err = h.runW5(t.Context())
	require.ErrorContains(t, err, "w5-503 attempted 1 times")

	// W5 w5-503 wrong Idempotency-Key.
	procSrv.Reset()
	procSrv.mu.Lock()
	procSrv.calls = append(procSrv.calls,
		ProcessorCall{JobID: "w5-400", StatusCode: http.StatusBadRequest},
		ProcessorCall{JobID: "w5-422", StatusCode: http.StatusUnprocessableEntity},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusServiceUnavailable, IdempotencyKey: "bad"},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusServiceUnavailable, IdempotencyKey: "bad"},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusOK, IdempotencyKey: "bad"},
		ProcessorCall{JobID: "w5-429", StatusCode: http.StatusOK},
	)
	procSrv.mu.Unlock()
	_, err = h.runW5(t.Context())
	require.ErrorContains(t, err, "w5-503 Idempotency-Key")

	// W5 w5-429 Retry-After violated.
	procSrv.Reset()
	now := time.Now()
	procSrv.mu.Lock()
	procSrv.calls = append(procSrv.calls,
		ProcessorCall{JobID: "w5-400", StatusCode: http.StatusBadRequest},
		ProcessorCall{JobID: "w5-422", StatusCode: http.StatusUnprocessableEntity},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusServiceUnavailable, IdempotencyKey: "w5-503"},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusServiceUnavailable, IdempotencyKey: "w5-503"},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusOK, IdempotencyKey: "w5-503"},
		ProcessorCall{JobID: "w5-429", StatusCode: http.StatusTooManyRequests, RetryAfterSecs: 2, IdempotencyKey: "w5-429", At: now},
		ProcessorCall{JobID: "w5-429", StatusCode: http.StatusOK, IdempotencyKey: "w5-429", At: now.Add(100 * time.Millisecond)},
	)
	procSrv.mu.Unlock()
	_, err = h.runW5(t.Context())
	require.ErrorContains(t, err, "Retry-After=2s")

	// W6 poison job retried (>1 attempt).
	procSrv.Reset()
	procSrv.mu.Lock()
	procSrv.calls = append(procSrv.calls,
		ProcessorCall{JobID: "w6-poison-1", StatusCode: http.StatusUnprocessableEntity},
		ProcessorCall{JobID: "w6-poison-1", StatusCode: http.StatusUnprocessableEntity},
		ProcessorCall{JobID: "w6-poison-2", StatusCode: http.StatusBadRequest},
		ProcessorCall{JobID: "w6-poison-3", StatusCode: http.StatusUnprocessableEntity},
		ProcessorCall{JobID: "w6-good-1", StatusCode: http.StatusOK},
		ProcessorCall{JobID: "w6-good-2", StatusCode: http.StatusOK},
		ProcessorCall{JobID: "w6-good-3", StatusCode: http.StatusOK},
		ProcessorCall{JobID: "w6-followup-1", StatusCode: http.StatusOK},
		ProcessorCall{JobID: "w6-followup-2", StatusCode: http.StatusOK},
	)
	procSrv.mu.Unlock()
	_, err = h.runW6(t.Context())
	require.ErrorContains(t, err, "w6-poison-1 attempted 2 times")

	// W6 nonzero ack-pending after settle.
	procSrv.Reset()
	procSrv.mu.Lock()
	procSrv.calls = append(procSrv.calls,
		ProcessorCall{JobID: "w6-poison-1", StatusCode: http.StatusUnprocessableEntity},
		ProcessorCall{JobID: "w6-poison-2", StatusCode: http.StatusBadRequest},
		ProcessorCall{JobID: "w6-poison-3", StatusCode: http.StatusUnprocessableEntity},
		ProcessorCall{JobID: "w6-good-1", StatusCode: http.StatusOK},
		ProcessorCall{JobID: "w6-good-2", StatusCode: http.StatusOK},
		ProcessorCall{JobID: "w6-good-3", StatusCode: http.StatusOK},
		ProcessorCall{JobID: "w6-followup-1", StatusCode: http.StatusOK},
		ProcessorCall{JobID: "w6-followup-2", StatusCode: http.StatusOK},
	)
	procSrv.mu.Unlock()
	sys.jsAudit.TotalAckPending = 2
	_, err = h.runW6(t.Context())
	require.ErrorContains(t, err, "expected 0 JetStream ack-pending messages")
	sys.jsAudit.TotalAckPending = 0

	// W7 timeout waiting for in-flight job.
	_, err = h.runW7(t.Context())
	require.ErrorContains(t, err, "timed out waiting for w7")

	// W8 timeout waiting for in-flight job.
	_, err = h.runW8(t.Context())
	require.ErrorContains(t, err, "timed out waiting for w8")
}

func sendHeldRequest(t *testing.T, procSrv *MockProcessorServer, workerID, jobID string) <-chan struct{} {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			procSrv.mu.Lock()
			_, armed := procSrv.holds[jobID]
			procSrv.mu.Unlock()
			if armed {
				break
			}
			if err := sleepCtx(t.Context(), 5*time.Millisecond); err != nil {
				return
			}
		}
		body := []byte(`{"job_id":"` + jobID + `","payload":{}}`)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, procSrv.WorkerURL(workerID)+"/process", bytes.NewReader(body))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := procSrv.srv.Client().Do(req)
		if err == nil {
			if closeErr := resp.Body.Close(); closeErr != nil {
				return
			}
		}
	}()
	return done
}

func TestScenarios_Worker2KillAndDrainErrors(t *testing.T) {
	t.Parallel()
	sys := newFakeSieveSystem(t)
	procSrv := NewMockProcessorServer()
	t.Cleanup(procSrv.Close)

	var statusMu sync.Mutex
	jobStatus := "processing"
	stubMux := http.NewServeMux()
	stubMux.HandleFunc("POST /v1/jobs", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})
	stubMux.HandleFunc("GET /v1/jobs/{job_id}", func(w http.ResponseWriter, r *http.Request) {
		statusMu.Lock()
		st := jobStatus
		statusMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(jobStatusResp{JobID: r.PathValue("job_id"), Status: st})
	})
	stubAPI := httptest.NewServer(stubMux)
	t.Cleanup(stubAPI.Close)

	setStatus := func(st string) {
		statusMu.Lock()
		jobStatus = st
		statusMu.Unlock()
	}

	deps := testDeps(sys)
	deps.holdDuration = 10 * time.Millisecond

	h := &harness{
		cfg:         SuiteConfig{NATSURL: "nats://test:4222"},
		deps:        deps,
		proc:        procSrv,
		client:      stubAPI.Client(),
		apiURL:      stubAPI.URL,
		worker1Proc: &fakeProc{},
		worker2Proc: &fakeProc{
			killFn: func() error { return errors.New("w2 kill err") },
			stopFn: func(context.Context) error { return errors.New("w2 stop err") },
		},
	}

	done7 := sendHeldRequest(t, procSrv, worker2ID, "w7-kill-job")
	_, err := h.runW7(t.Context())
	<-done7
	require.ErrorContains(t, err, "sigkill worker-2")

	done8 := sendHeldRequest(t, procSrv, worker2ID, "w8-drain-job")
	_, err = h.runW8(t.Context())
	<-done8
	require.ErrorContains(t, err, "graceful SIGTERM drain failed on worker-2")

	// W7 & W8 restart failure after kill/drain succeeds.
	h.worker2Proc = &fakeProc{
		killFn: func() error {
			setStatus("completed")
			return nil
		},
		stopFn: func(context.Context) error {
			setStatus("completed")
			return nil
		},
	}
	sys.startWorkerErr = errors.New("restart boom")
	setStatus("processing")
	done7b := sendHeldRequest(t, procSrv, worker2ID, "w7-kill-job")
	_, err = h.runW7(t.Context())
	<-done7b
	require.ErrorContains(t, err, "restart worker-2 after sigkill")

	h.worker2Proc = &fakeProc{
		stopFn: func(context.Context) error {
			setStatus("completed")
			return nil
		},
	}
	setStatus("processing")
	done8b := sendHeldRequest(t, procSrv, worker2ID, "w8-drain-job")
	_, err = h.runW8(t.Context())
	<-done8b
	require.ErrorContains(t, err, "restart worker-2 after drain")

	// W8 aborted call detection during drain.
	setStatus("processing")
	h.worker2Proc = &fakeProc{
		stopFn: func(context.Context) error {
			procSrv.mu.Lock()
			procSrv.abortedCalls++
			procSrv.mu.Unlock()
			return nil
		},
	}
	done8c := sendHeldRequest(t, procSrv, worker2ID, "w8-drain-job")
	_, err = h.runW8(t.Context())
	<-done8c
	require.ErrorContains(t, err, "aborted during SIGTERM drain")

	// W7 worker-1 kill error.
	setStatus("processing")
	h.worker1Proc = &fakeProc{killFn: func() error { return errors.New("w1 kill err") }}
	done7c := sendHeldRequest(t, procSrv, worker1ID, "w7-kill-job")
	_, err = h.runW7(t.Context())
	<-done7c
	require.ErrorContains(t, err, "sigkill worker-1")
}

func TestScenarios_JobStatusAndIdempotencyViolations(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	statuses := map[string]string{}
	statusCodes := map[string]int{}
	onPost := func(string) {}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/jobs", func(w http.ResponseWriter, r *http.Request) {
		var req jobSubmission
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.JobID == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		fn := onPost
		mu.Unlock()
		fn(req.JobID)
		w.WriteHeader(http.StatusAccepted)
	})
	mux.HandleFunc("GET /v1/jobs/{job_id}", func(w http.ResponseWriter, r *http.Request) {
		jobID := r.PathValue("job_id")
		mu.Lock()
		code, hasCode := statusCodes[jobID]
		st, hasStatus := statuses[jobID]
		mu.Unlock()
		if hasCode && code != http.StatusOK {
			w.WriteHeader(code)
			return
		}
		if !hasStatus {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(jobStatusResp{JobID: jobID, Status: st})
	})
	apiSrv := httptest.NewServer(mux)
	t.Cleanup(apiSrv.Close)

	sys := newFakeSieveSystem(t)
	procSrv := NewMockProcessorServer()
	t.Cleanup(procSrv.Close)

	deps := testDeps(sys)
	deps.convergeTimeout = 40 * time.Millisecond
	deps.w7RecoveryTimeout = 40 * time.Millisecond
	deps.holdDuration = 10 * time.Millisecond

	h := &harness{
		cfg:         SuiteConfig{NATSURL: "nats://test:4222"},
		deps:        deps,
		proc:        procSrv,
		client:      apiSrv.Client(),
		apiURL:      apiSrv.URL,
		worker1Proc: &fakeProc{},
		worker2Proc: &fakeProc{},
	}

	// W1 fails when GET /v1/jobs/w1-nonexistent does not return 404.
	mu.Lock()
	statuses["w1-nonexistent"] = "completed"
	mu.Unlock()
	_, err := h.runW1(t.Context())
	require.ErrorContains(t, err, "GET /v1/jobs/w1-nonexistent returned 200, want 404")

	// W1 fails when job status does not reach completed.
	mu.Lock()
	delete(statuses, "w1-nonexistent")
	statuses["w1-job-1"] = "processing"
	mu.Unlock()
	procSrv.mu.Lock()
	for i := 1; i <= 5; i++ {
		id := "w1-job-" + strconv.Itoa(i)
		procSrv.calls = append(procSrv.calls, ProcessorCall{JobID: id, StatusCode: http.StatusOK, IdempotencyKey: id})
	}
	procSrv.mu.Unlock()
	_, err = h.runW1(t.Context())
	require.ErrorContains(t, err, "GET /v1/jobs/w1-job-1 did not reach status completed")

	// W2 fails when re-submitted completed job triggers a second processor call.
	procSrv.Reset()
	mu.Lock()
	for i := 1; i <= 5; i++ {
		id := "w2-dup-" + strconv.Itoa(i)
		statuses[id] = "completed"
		procSrv.mu.Lock()
		procSrv.calls = append(procSrv.calls, ProcessorCall{JobID: id, StatusCode: http.StatusOK})
		procSrv.mu.Unlock()
	}
	resubmits := 0
	onPost = func(jobID string) {
		if jobID == "w2-dup-1" {
			mu.Lock()
			resubmits++
			count := resubmits
			mu.Unlock()
			if count > 10 {
				procSrv.mu.Lock()
				procSrv.calls = append(procSrv.calls, ProcessorCall{JobID: "w2-dup-1", StatusCode: http.StatusOK})
				procSrv.mu.Unlock()
			}
		}
	}
	mu.Unlock()
	_, err = h.runW2(t.Context())
	require.ErrorContains(t, err, "re-submitted completed job w2-dup-1 executed 2 times, want 1")
	mu.Lock()
	onPost = func(string) {}
	mu.Unlock()

	// W5 fails when w5-400 does not reach status failed.
	procSrv.Reset()
	now := time.Now()
	procSrv.mu.Lock()
	procSrv.calls = append(procSrv.calls,
		ProcessorCall{JobID: "w5-400", StatusCode: http.StatusBadRequest},
		ProcessorCall{JobID: "w5-422", StatusCode: http.StatusUnprocessableEntity},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusServiceUnavailable, IdempotencyKey: "w5-503"},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusServiceUnavailable, IdempotencyKey: "w5-503"},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusOK, IdempotencyKey: "w5-503"},
		ProcessorCall{JobID: "w5-429", StatusCode: http.StatusTooManyRequests, RetryAfterSecs: 2, IdempotencyKey: "w5-429", At: now},
		ProcessorCall{JobID: "w5-429", StatusCode: http.StatusOK, IdempotencyKey: "w5-429", At: now.Add(2 * time.Second)},
	)
	procSrv.mu.Unlock()
	mu.Lock()
	statuses["w5-400"] = "processing"
	mu.Unlock()
	_, err = h.runW5(t.Context())
	require.ErrorContains(t, err, "GET /v1/jobs/w5-400 did not reach status failed")

	// W7 fails when held job is not in processing status.
	procSrv.Reset()
	mu.Lock()
	delete(statuses, "w7-kill-job")
	mu.Unlock()
	done7 := sendHeldRequest(t, procSrv, worker1ID, "w7-kill-job")
	_, err = h.runW7(t.Context())
	<-done7
	require.ErrorContains(t, err, "GET /v1/jobs/w7-kill-job while held = (404")

	// W8 fails when held job is not in processing status.
	procSrv.Reset()
	mu.Lock()
	delete(statuses, "w8-drain-job")
	mu.Unlock()
	done8 := sendHeldRequest(t, procSrv, worker1ID, "w8-drain-job")
	_, err = h.runW8(t.Context())
	<-done8
	require.ErrorContains(t, err, "GET /v1/jobs/w8-drain-job while held = (404")
}

func TestRealRuntimeOps_BuildWorkerFailAndStartAPIHealthy(t *testing.T) {
	t.Parallel()
	ops := newRealRuntimeOps()
	calls := 0
	ops.runCmd = func(_ context.Context, _, _ string, _ ...string) ([]byte, error) {
		calls++
		if calls == 2 {
			return []byte("worker err"), errors.New("exit 1")
		}
		return []byte("ok"), nil
	}
	_, _, _, err := ops.BuildBinaries(t.Context(), "/tmp/ws")
	require.ErrorContains(t, err, "build ./cmd/worker")

	ops.healthTimeout = 2 * time.Second
	ops.healthInterval = 10 * time.Millisecond
	ops.startProc = func(_ context.Context, _, _ string, env []string) (ProcessHandle, error) {
		var port string
		for _, kv := range env {
			if after, ok := strings.CutPrefix(kv, "HTTP_PORT="); ok {
				port = after
			}
		}
		srv := &http.Server{
			Addr: "127.0.0.1:" + port,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			}),
			ReadHeaderTimeout: time.Second,
		}
		go func() {
			if serveErr := srv.ListenAndServe(); serveErr != nil {
				return
			}
		}()
		return &fakeProc{
			stopFn: func(ctx context.Context) error { return srv.Shutdown(ctx) },
			killFn: func() error { return srv.Close() },
		}, nil
	}
	baseURL, proc, err := ops.StartAPI(t.Context(), SuiteConfig{WorkspaceDir: "/tmp/ws"}, "/fake/api")
	require.NoError(t, err)
	require.Contains(t, baseURL, "http://127.0.0.1:")
	require.NoError(t, proc.Stop(t.Context()))
}

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "sieve-helper-print-cwd" {
		wd, err := os.Getwd()
		if err != nil {
			os.Exit(2)
		}
		if _, err := os.Stdout.WriteString(wd); err != nil {
			os.Exit(2)
		}
		os.Exit(0)
	}
	if os.Getenv("SIEVE_HELPER_PROCESS") == "1" {
		if err := os.WriteFile("marker.txt", []byte(os.Getenv("SIEVE_HELPER_MARKER")), 0o600); err != nil {
			os.Exit(2)
		}
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGTERM)
		if err := os.WriteFile("ready.txt", []byte("ready"), 0o600); err != nil {
			os.Exit(2)
		}
		timer := time.NewTimer(5 * time.Second)
		select {
		case <-sigCh:
			timer.Stop()
			os.Exit(0)
		case <-timer.C:
			os.Exit(3)
		}
	}
	os.Exit(m.Run())
}

func TestRealRuntimeOps_TestBinaryHelper(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	require.NoError(t, err)

	ops := newRealRuntimeOps()

	cmdDir := t.TempDir()
	out, err := ops.runCmd(t.Context(), cmdDir, exe, "sieve-helper-print-cwd")
	require.NoError(t, err)
	require.Equal(t, cmdDir, strings.TrimSpace(string(out)))

	procDir := t.TempDir()
	env := append(os.Environ(), "SIEVE_HELPER_PROCESS=1", "SIEVE_HELPER_MARKER=ok-marker")
	proc, err := ops.startProc(t.Context(), procDir, exe, env)
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		_, statErr := os.Stat(filepath.Join(procDir, "ready.txt"))
		return statErr == nil
	}, 2*time.Second, 10*time.Millisecond)

	rawMarker, err := os.ReadFile(filepath.Join(procDir, "marker.txt"))
	require.NoError(t, err)
	require.Equal(t, "ok-marker", string(rawMarker))
	require.NoError(t, proc.Stop(t.Context()))
}

type setupFailRuntimeOps struct {
	RuntimeOps

	apiProc        ProcessHandle
	worker1Proc    ProcessHandle
	worker2Err     error
	workerStartNum int
}

func (*setupFailRuntimeOps) BuildBinaries(context.Context, string) (string, string, func(), error) {
	return "api-bin", "worker-bin", func() {}, nil
}

func (o *setupFailRuntimeOps) StartAPI(context.Context, SuiteConfig, string) (string, ProcessHandle, error) {
	return "http://127.0.0.1:1", o.apiProc, nil
}

func (o *setupFailRuntimeOps) StartWorker(context.Context, SuiteConfig, string, string) (ProcessHandle, error) {
	o.workerStartNum++
	if o.workerStartNum == 1 {
		return o.worker1Proc, nil
	}
	return nil, o.worker2Err
}

func TestRunSuite_Worker2StartFailureKillsStartedHandles(t *testing.T) {
	t.Parallel()

	apiKilled := false
	worker1Killed := false
	ops := &setupFailRuntimeOps{
		apiProc: &fakeProc{killFn: func() error {
			apiKilled = true
			return errors.New("api kill failed")
		}},
		worker1Proc: &fakeProc{killFn: func() error {
			worker1Killed = true
			return errors.New("worker1 kill failed")
		}},
		worker2Err: errors.New("worker2 boot failed"),
	}

	report := RunSuite(t.Context(), SuiteConfig{
		deps: &suiteDeps{ops: ops},
	})
	require.Equal(t, SpecName, report.Spec)
	require.Equal(t, 1, report.FailedCount)
	require.Len(t, report.Scenarios, 1)
	require.Equal(t, "SETUP", report.Scenarios[0].ID)
	require.False(t, report.Scenarios[0].Passed)
	require.Contains(t, report.Scenarios[0].Detail, "worker2 boot failed")
	require.True(t, apiKilled)
	require.True(t, worker1Killed)
}

func TestRunSuite_DefaultDepsSetupFailure(t *testing.T) {
	t.Parallel()

	report := RunSuite(t.Context(), SuiteConfig{
		WorkspaceDir: filepath.Join(t.TempDir(), "nonexistent"),
	})
	require.Equal(t, SpecName, report.Spec)
	require.Equal(t, 1, report.FailedCount)
	require.Len(t, report.Scenarios, 1)
	require.Equal(t, "SETUP", report.Scenarios[0].ID)
	require.False(t, report.Scenarios[0].Passed)
}
