package backgroundrunner

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testWait = 5 * time.Second

// policyFunc адаптирует функцию к интерфейсу Policy.
type policyFunc func(Failure) Action

func (f policyFunc) OnFailure(failure Failure) Action {
	return f(failure)
}

// recordingPolicy запоминает ошибки работ и всегда возвращает заданное действие.
type recordingPolicy struct {
	mu       sync.Mutex
	failures []Failure
	action   Action
}

func (p *recordingPolicy) OnFailure(f Failure) Action {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.failures = append(p.failures, f)
	return p.action
}

func (p *recordingPolicy) records() []Failure {
	p.mu.Lock()
	defer p.mu.Unlock()

	return append([]Failure(nil), p.failures...)
}

// recordingLogger запоминает сообщения, переданные политикам и работам.
type recordingLogger struct {
	mu    sync.Mutex
	infos []string
	errs  []error
}

func (l *recordingLogger) Info(msg string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.infos = append(l.infos, msg)
}

func (l *recordingLogger) Error(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.errs = append(l.errs, err)
}

func (l *recordingLogger) messages() []string {
	l.mu.Lock()
	defer l.mu.Unlock()

	return append([]string(nil), l.infos...)
}

func (l *recordingLogger) errors() []error {
	l.mu.Lock()
	defer l.mu.Unlock()

	return append([]error(nil), l.errs...)
}

func newTestRunner(t *testing.T, policy Policy, opts ...Option) *Runner {
	t.Helper()

	r, err := NewRunner(policy, opts...)
	require.NoError(t, err)
	require.NotNil(t, r)
	t.Cleanup(r.StopAll)

	return r
}

func waitSignal(t *testing.T, ch <-chan struct{}, msg string) {
	t.Helper()

	select {
	case <-ch:
	case <-time.After(testWait):
		t.Fatalf("%s: не дождались сигнала", msg)
	}
}

func stopPolicy() Policy {
	return policyFunc(func(Failure) Action {
		return Action{Kind: ActionStop}
	})
}

// gracefulTestJob завершается по Stop, не дожидаясь отмены контекста.
type gracefulTestJob struct {
	err       error
	started   chan struct{}
	stopCh    chan struct{}
	ctxErr    chan error
	stopOnce  sync.Once
	stopCalls atomic.Int32
}

func newGracefulTestJob(err error) *gracefulTestJob {
	return &gracefulTestJob{
		err:     err,
		started: make(chan struct{}),
		stopCh:  make(chan struct{}),
		ctxErr:  make(chan error, 1),
	}
}

func (j *gracefulTestJob) Run(ctx context.Context) error {
	close(j.started)
	<-j.stopCh
	j.ctxErr <- ctx.Err()
	return j.err
}

func (j *gracefulTestJob) Stop() {
	j.stopCalls.Add(1)
	j.stopOnce.Do(func() {
		close(j.stopCh)
	})
}

// stubbornTestJob не реагирует на Stop и завершается только по контексту.
type stubbornTestJob struct {
	started   chan struct{}
	canceled  chan struct{}
	stopCalls atomic.Int32
}

func newStubbornTestJob() *stubbornTestJob {
	return &stubbornTestJob{
		started:  make(chan struct{}),
		canceled: make(chan struct{}),
	}
}

func (j *stubbornTestJob) Run(ctx context.Context) error {
	close(j.started)
	<-ctx.Done()
	close(j.canceled)
	return ctx.Err()
}

func (j *stubbornTestJob) Stop() {
	j.stopCalls.Add(1)
}

// stopSignalTestJob сразу возвращает ошибку и сообщает о вызове Stop.
type stopSignalTestJob struct {
	err        error
	stopCalled chan struct{}
	stopOnce   sync.Once
}

func newStopSignalTestJob(err error) *stopSignalTestJob {
	return &stopSignalTestJob{
		err:        err,
		stopCalled: make(chan struct{}),
	}
}

func (j *stopSignalTestJob) Run(context.Context) error {
	return j.err
}

func (j *stopSignalTestJob) Stop() {
	j.stopOnce.Do(func() {
		close(j.stopCalled)
	})
}

func assertJobContextNotCanceled(t *testing.T, job *gracefulTestJob) {
	t.Helper()

	select {
	case err := <-job.ctxErr:
		assert.NoError(t, err, "контекст не должен отменяться при корректной остановке")
	case <-time.After(testWait):
		t.Fatal("работа должна завершиться после Stop")
	}
}

func TestNewRunner(t *testing.T) {
	t.Run("nil policy", func(t *testing.T) {
		r, err := NewRunner(nil)
		assert.ErrorIs(t, err, ErrNilPolicy)
		assert.Nil(t, r)
	})

	t.Run("valid policy", func(t *testing.T) {
		r, err := NewRunner(stopPolicy())
		require.NoError(t, err)
		require.NotNil(t, r)
		assert.NotNil(t, r.exit)
		assert.Equal(t, DefaultStopTimeout, r.stopTimeout)
		assert.False(t, r.IsRunning("payments"))
	})

	t.Run("custom stop timeout", func(t *testing.T) {
		r, err := NewRunner(stopPolicy(), WithStopTimeout(time.Minute))
		require.NoError(t, err)
		assert.Equal(t, time.Minute, r.stopTimeout)
	})

	t.Run("negative stop timeout", func(t *testing.T) {
		r, err := NewRunner(stopPolicy(), WithStopTimeout(-time.Second))
		require.NoError(t, err)
		assert.Zero(t, r.stopTimeout)
	})
}

func TestRunnerRunValidation(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	job := JobFunc(func(ctx context.Context) error {
		close(started)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})

	r := newTestRunner(t, stopPolicy())

	assert.ErrorIs(t, r.Run("", job), ErrEmptyName)
	assert.ErrorIs(t, r.Run("payments", nil), ErrNilJob)
	assert.ErrorIs(t, r.Run("payments", JobFunc(nil)), ErrNilJob)

	require.NoError(t, r.Run("payments", job))
	err := r.Run("payments", job)
	assert.ErrorIs(t, err, ErrAlreadyRunning)
	assert.Contains(t, err.Error(), "payments")

	waitSignal(t, started, "работа должна запуститься")
	close(release)
	r.Wait()
	assert.False(t, r.IsRunning("payments"))

	// после завершения имя можно использовать снова
	require.NoError(t, r.Run("payments", JobFunc(func(context.Context) error {
		return nil
	})))
	r.Wait()
}

func TestRunnerRunDoesNotWaitForJob(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})

	r := newTestRunner(t, stopPolicy())
	require.NoError(t, r.Run("payments", JobFunc(func(context.Context) error {
		close(started)
		<-release
		close(finished)
		return nil
	})))

	waitSignal(t, started, "работа должна запуститься")

	select {
	case <-finished:
		t.Fatal("Run не должен ждать завершения работы")
	default:
	}

	close(release)

	select {
	case <-finished:
	case <-time.After(testWait):
		t.Fatal("работа должна завершиться после снятия блокировки")
	}

	r.Wait()
	assert.False(t, r.IsRunning("payments"))
}

func TestRunnerWait(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})

	r := newTestRunner(t, stopPolicy())
	require.NoError(t, r.Run("payments", JobFunc(func(context.Context) error {
		close(started)
		<-release
		return nil
	})))

	waitSignal(t, started, "работа должна запуститься")

	waited := make(chan struct{})
	go func() {
		r.Wait()
		close(waited)
	}()

	select {
	case <-waited:
		t.Fatal("Wait не должен завершаться до окончания работы")
	case <-time.After(20 * time.Millisecond):
	}

	close(release)
	waitSignal(t, waited, "Wait должен дождаться работы")
}

func TestRunnerStopDoesNotApplyPolicy(t *testing.T) {
	policy := &recordingPolicy{}
	started := make(chan struct{})

	// JobFunc не умеет корректно останавливаться, поэтому контекст будет
	// отменён после короткого grace-периода.
	r := newTestRunner(t, policy, WithStopTimeout(20*time.Millisecond))
	require.NoError(t, r.Run("payments", JobFunc(func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		return errors.New("работа остановлена")
	})))

	waitSignal(t, started, "работа должна запуститься")
	require.NoError(t, r.Stop("payments"))

	assert.Empty(t, policy.records(), "остановка через Stop не является ошибкой работы")
	assert.False(t, r.IsRunning("payments"))
	assert.ErrorIs(t, r.Stop("payments"), ErrJobNotFound)
}

func TestRunnerStopGracefully(t *testing.T) {
	policy := &recordingPolicy{}
	job := newGracefulTestJob(errors.New("работа остановлена по сигналу"))

	r := newTestRunner(t, policy, WithStopTimeout(time.Second))
	require.NoError(t, r.Run("payments", job))
	waitSignal(t, job.started, "работа должна запуститься")

	require.NoError(t, r.Stop("payments"))

	assertJobContextNotCanceled(t, job)
	assert.EqualValues(t, 1, job.stopCalls.Load(), "Job.Stop должен быть вызван ровно один раз")
	assert.Empty(t, policy.records(), "ошибка после Stop не должна попадать в политику")
	assert.False(t, r.IsRunning("payments"))
}

func TestRunnerStopTimeoutCancelsContext(t *testing.T) {
	const timeout = 20 * time.Millisecond

	policy := &recordingPolicy{}
	job := newStubbornTestJob()

	r := newTestRunner(t, policy, WithStopTimeout(timeout))
	require.NoError(t, r.Run("payments", job))
	waitSignal(t, job.started, "работа должна запуститься")

	begin := time.Now()
	require.NoError(t, r.Stop("payments"))

	assert.GreaterOrEqual(t, time.Since(begin), timeout)
	assert.EqualValues(t, 1, job.stopCalls.Load())
	assert.Empty(t, policy.records(), "остановка по таймауту не является ошибкой работы")
	assert.False(t, r.IsRunning("payments"))

	select {
	case <-job.canceled:
	default:
		t.Fatal("контекст должен быть отменён после истечения таймаута")
	}
}

func TestRunnerStopZeroTimeout(t *testing.T) {
	job := newStubbornTestJob()
	r := newTestRunner(t, stopPolicy(), WithStopTimeout(0))
	require.NoError(t, r.Run("payments", job))
	waitSignal(t, job.started, "работа должна запуститься")

	begin := time.Now()
	require.NoError(t, r.Stop("payments"))

	assert.Less(t, time.Since(begin), time.Second, "при нулевом таймауте не должно быть ожидания")
	assert.EqualValues(t, 1, job.stopCalls.Load())

	select {
	case <-job.canceled:
	default:
		t.Fatal("при нулевом таймауте контекст должен быть отменён сразу")
	}
}

func TestRunnerStopPreventsExit(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	policy := policyFunc(func(Failure) Action {
		close(entered)
		<-release
		return Action{Kind: ActionExit, ExitCode: 1}
	})

	job := newStopSignalTestJob(errors.New("boom"))
	var exits atomic.Int32

	r := newTestRunner(t, policy,
		WithExitFunc(func(int) { exits.Add(1) }),
		WithStopTimeout(time.Second),
	)
	require.NoError(t, r.Run("payments", job))
	waitSignal(t, entered, "политика должна получить ошибку")

	stopped := make(chan error, 1)
	go func() {
		stopped <- r.Stop("payments")
	}()

	waitSignal(t, job.stopCalled, "Job.Stop должен быть вызван")
	close(release)

	select {
	case err := <-stopped:
		require.NoError(t, err)
	case <-time.After(testWait):
		t.Fatal("Stop должен дождаться завершения работы")
	}

	assert.Zero(t, exits.Load(), "запрос остановки должен отменять ActionExit")
}

func TestRunnerConcurrentStopCallsJobStopOnce(t *testing.T) {
	const goroutines = 16

	job := newGracefulTestJob(nil)
	r := newTestRunner(t, stopPolicy(), WithStopTimeout(time.Second))
	require.NoError(t, r.Run("payments", job))
	waitSignal(t, job.started, "работа должна запуститься")

	results := make(chan error, goroutines)
	var wg sync.WaitGroup
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- r.Stop("payments")
		}()
	}
	wg.Wait()
	close(results)

	for err := range results {
		if err != nil {
			assert.ErrorIs(t, err, ErrJobNotFound)
		}
	}

	assert.EqualValues(t, 1, job.stopCalls.Load(), "Job.Stop должен быть вызван ровно один раз")
	assertJobContextNotCanceled(t, job)
}

func TestRunnerStopUnknown(t *testing.T) {
	r := newTestRunner(t, stopPolicy())

	assert.ErrorIs(t, r.Stop("payments"), ErrJobNotFound)
	assert.ErrorIs(t, r.Stop(""), ErrEmptyName)
}

func TestWait(t *testing.T) {
	t.Run("zero delay", func(t *testing.T) {
		assert.True(t, wait(context.Background(), make(chan struct{}), 0))
	})

	t.Run("zero delay context canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		assert.False(t, wait(ctx, make(chan struct{}), 0))
	})

	t.Run("zero delay stop requested", func(t *testing.T) {
		stop := make(chan struct{})
		close(stop)

		assert.False(t, wait(context.Background(), stop, 0))
	})

	t.Run("delay expires", func(t *testing.T) {
		assert.True(t, wait(context.Background(), make(chan struct{}), time.Millisecond))
	})

	t.Run("delay context canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		assert.False(t, wait(ctx, make(chan struct{}), time.Hour))
	})

	t.Run("delay stop requested", func(t *testing.T) {
		stop := make(chan struct{})
		close(stop)

		assert.False(t, wait(context.Background(), stop, time.Hour))
	})
}

func TestRunnerStopAll(t *testing.T) {
	policy := &recordingPolicy{}
	started := make(chan struct{}, 2)
	job := JobFunc(func(ctx context.Context) error {
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	})

	r := newTestRunner(t, policy, WithStopTimeout(20*time.Millisecond))
	require.NoError(t, r.Run("payments", job))
	require.NoError(t, r.Run("billing", job))

	waitSignal(t, started, "работа payments должна запуститься")
	waitSignal(t, started, "работа billing должна запуститься")

	r.StopAll()

	assert.False(t, r.IsRunning("payments"))
	assert.False(t, r.IsRunning("billing"))
	assert.Empty(t, policy.records())
	assert.NotPanics(t, r.StopAll, "повторный StopAll безопасен")
}

func TestRunnerStopAllGracefully(t *testing.T) {
	policy := &recordingPolicy{}
	payments := newGracefulTestJob(errors.New("payments остановлена"))
	billing := newGracefulTestJob(errors.New("billing остановлена"))

	r := newTestRunner(t, policy, WithStopTimeout(time.Second))
	require.NoError(t, r.Run("payments", payments))
	require.NoError(t, r.Run("billing", billing))

	waitSignal(t, payments.started, "работа payments должна запуститься")
	waitSignal(t, billing.started, "работа billing должна запуститься")

	r.StopAll()

	assertJobContextNotCanceled(t, payments)
	assertJobContextNotCanceled(t, billing)
	assert.EqualValues(t, 1, payments.stopCalls.Load())
	assert.EqualValues(t, 1, billing.stopCalls.Load())
	assert.Empty(t, policy.records())
	assert.False(t, r.IsRunning("payments"))
	assert.False(t, r.IsRunning("billing"))
}

func TestRunnerStopInterruptsRestartDelay(t *testing.T) {
	handled := make(chan struct{}, 1)
	policy := policyFunc(func(Failure) Action {
		select {
		case handled <- struct{}{}:
		default:
		}
		return Action{Kind: ActionRestart, Delay: time.Hour}
	})

	r := newTestRunner(t, policy)
	require.NoError(t, r.Run("payments", JobFunc(func(context.Context) error {
		return errors.New("boom")
	})))

	waitSignal(t, handled, "политика должна обработать ошибку")

	stopped := make(chan error, 1)
	go func() {
		stopped <- r.Stop("payments")
	}()

	select {
	case err := <-stopped:
		require.NoError(t, err)
	case <-time.After(testWait):
		t.Fatal("Stop должен прервать паузу перед перезапуском")
	}

	assert.False(t, r.IsRunning("payments"))
}

func TestRunnerConcurrentRunSameName(t *testing.T) {
	const goroutines = 32

	release := make(chan struct{})
	job := JobFunc(func(ctx context.Context) error {
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})

	r := newTestRunner(t, stopPolicy())

	results := make(chan error, goroutines)
	var wg sync.WaitGroup
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- r.Run("payments", job)
		}()
	}
	wg.Wait()
	close(results)

	var started int
	for err := range results {
		if err == nil {
			started++
			continue
		}
		assert.ErrorIs(t, err, ErrAlreadyRunning)
	}

	assert.Equal(t, 1, started, "запуститься должна ровно одна работа")
	close(release)
	r.Wait()
}

func TestRunnerPanicBecomesError(t *testing.T) {
	logger := &recordingLogger{}
	r := newTestRunner(t, NewLogPolicy(logger))

	require.NoError(t, r.Run("payments", JobFunc(func(context.Context) error {
		panic("boom")
	})))
	r.Wait()

	errs := logger.errors()
	require.Len(t, errs, 1)
	assert.Contains(t, errs[0].Error(), "payments")
	assert.Contains(t, errs[0].Error(), "panic")
	assert.Contains(t, errs[0].Error(), "boom")
}
