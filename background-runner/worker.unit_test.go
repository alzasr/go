package backgroundrunner

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// lockerFunc адаптирует функцию к интерфейсу WorkerWithCursorLocker.
type lockerFunc[T any] func(
	context.Context,
	func(context.Context, *T) (*T, error),
) error

func (f lockerFunc[T]) WithLock(
	ctx context.Context,
	job func(context.Context, *T) (*T, error),
) error {
	return f(ctx, job)
}

// workerJobFunc адаптирует функцию к интерфейсу WorkerWithCursorJob.
type workerJobFunc[T any] func(context.Context, T) (T, int64, error)

func (f workerJobFunc[T]) Do(ctx context.Context, cursor T) (T, int64, error) {
	return f(ctx, cursor)
}

func waitWorkerResult(t *testing.T, errCh <-chan error) error {
	t.Helper()

	select {
	case err := <-errCh:
		return err
	case <-time.After(testWait):
		t.Fatal("worker Run не завершился за отведённое время")
		return nil
	}
}

func hasLogMessage(logger *recordingLogger, substr string) bool {
	for _, msg := range logger.messages() {
		if strings.Contains(msg, substr) {
			return true
		}
	}
	return false
}

func TestWorkerWithCursorName(t *testing.T) {
	w := NewRatingSender[int]("payments", nil, nil, nil, WokerWithCursorConfig{})

	assert.Equal(t, "payments", w.Name())
}

func TestWorkerWithCursorRunProcessesCursors(t *testing.T) {
	logger := &recordingLogger{}
	processed := make(chan int, 16)

	var cursor *int
	locker := lockerFunc[int](func(
		ctx context.Context,
		fn func(context.Context, *int) (*int, error),
	) error {
		next, err := fn(ctx, cursor)
		if err != nil {
			return err
		}
		cursor = next
		return nil
	})
	job := workerJobFunc[int](func(_ context.Context, value int) (int, int64, error) {
		processed <- value
		return value + 1, 1, nil
	})
	w := NewRatingSender("payments", locker, job, logger, WokerWithCursorConfig{})
	t.Cleanup(w.Stop)

	errCh := make(chan error, 1)
	go func() {
		errCh <- w.Run(context.Background())
	}()

	for want := 0; want < 3; want++ {
		select {
		case got := <-processed:
			assert.Equal(t, want, got)
		case <-time.After(testWait):
			t.Fatalf("не дождались обработки курсора %d", want)
		}
	}

	w.Stop()
	require.NoError(t, waitWorkerResult(t, errCh))

	messages := logger.messages()
	assert.Contains(t, messages, "payments: interation start")
	assert.Contains(t, messages, "payments: interation stop")
}

func TestWorkerWithCursorRunAlreadyRunning(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once

	locker := lockerFunc[int](func(
		_ context.Context,
		_ func(context.Context, *int) (*int, error),
	) error {
		once.Do(func() { close(entered) })
		<-release
		return nil
	})
	w := NewRatingSender("payments", locker, workerJobFunc[int](nil), nil, WokerWithCursorConfig{})
	t.Cleanup(w.Stop)

	errCh := make(chan error, 1)
	go func() {
		errCh <- w.Run(context.Background())
	}()
	waitSignal(t, entered, "worker не начал выполнение")

	require.ErrorIs(t, w.Run(context.Background()), ErrAlreadyRunning)

	close(release)
	w.Stop()
	require.NoError(t, waitWorkerResult(t, errCh))
}

func TestWorkerWithCursorRunStopsOnContextCancel(t *testing.T) {
	entered := make(chan struct{})
	var once sync.Once

	locker := lockerFunc[int](func(
		ctx context.Context,
		_ func(context.Context, *int) (*int, error),
	) error {
		once.Do(func() { close(entered) })
		<-ctx.Done()
		return ctx.Err()
	})
	w := NewRatingSender("payments", locker, workerJobFunc[int](nil), nil, WokerWithCursorConfig{})
	t.Cleanup(w.Stop)

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- w.Run(ctx)
	}()
	waitSignal(t, entered, "worker не начал выполнение")

	cancel()
	require.NoError(t, waitWorkerResult(t, errCh))
}

func TestWorkerWithCursorStopInterruptsWork(t *testing.T) {
	entered := make(chan struct{})
	var once sync.Once

	locker := lockerFunc[int](func(
		ctx context.Context,
		_ func(context.Context, *int) (*int, error),
	) error {
		once.Do(func() { close(entered) })
		<-ctx.Done()
		return ctx.Err()
	})
	w := NewRatingSender("payments", locker, workerJobFunc[int](nil), nil, WokerWithCursorConfig{})
	t.Cleanup(w.Stop)

	errCh := make(chan error, 1)
	go func() {
		errCh <- w.Run(context.Background())
	}()
	waitSignal(t, entered, "worker не начал выполнение")

	w.Stop()
	require.NoError(t, waitWorkerResult(t, errCh))
}

func TestWorkerWithCursorStopInterruptsSleep(t *testing.T) {
	logger := &recordingLogger{}
	entered := make(chan struct{})
	var once sync.Once

	locker := lockerFunc[int](func(
		ctx context.Context,
		fn func(context.Context, *int) (*int, error),
	) error {
		once.Do(func() { close(entered) })
		_, err := fn(ctx, nil)
		return err
	})
	job := workerJobFunc[int](func(_ context.Context, cursor int) (int, int64, error) {
		return cursor, 0, nil
	})
	w := NewRatingSender("payments", locker, job, logger, WokerWithCursorConfig{
		SleepIfLessThan:  10,
		SleepTo:          time.Hour,
		SleepMinDuration: 0,
	})
	t.Cleanup(w.Stop)

	errCh := make(chan error, 1)
	go func() {
		errCh <- w.Run(context.Background())
	}()
	waitSignal(t, entered, "worker не начал выполнение")
	require.Eventually(t, func() bool {
		return hasLogMessage(logger, "sleep for")
	}, testWait, time.Millisecond, "worker не перешёл в сон")

	w.Stop()
	require.NoError(t, waitWorkerResult(t, errCh))
}

func TestWorkerWithCursorRunReturnsLockerErrorAndCanRestart(t *testing.T) {
	sentinel := errors.New("lock failed")
	started := make(chan struct{})
	var calls atomic.Int32

	locker := lockerFunc[int](func(
		ctx context.Context,
		_ func(context.Context, *int) (*int, error),
	) error {
		if calls.Add(1) == 1 {
			return sentinel
		}
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	w := NewRatingSender("payments", locker, workerJobFunc[int](nil), nil, WokerWithCursorConfig{})
	t.Cleanup(w.Stop)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	err := w.Run(ctx)
	require.ErrorIs(t, err, sentinel)
	assert.Contains(t, err.Error(), "with lock")

	errCh := make(chan error, 1)
	go func() {
		errCh <- w.Run(ctx)
	}()
	waitSignal(t, started, "worker не перезапустился после ошибки")

	cancel()
	require.NoError(t, waitWorkerResult(t, errCh))
}

func TestWorkerWithCursorStopBeforeRunAndTwice(t *testing.T) {
	w := NewRatingSender[int]("payments", nil, nil, nil, WokerWithCursorConfig{})

	assert.NotPanics(t, w.Stop)
	assert.NotPanics(t, w.Stop)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- w.Run(ctx)
	}()

	require.NoError(t, waitWorkerResult(t, errCh))
}

func TestWorkerWithCursorWorkWithCursorUsesZeroValue(t *testing.T) {
	logger := &recordingLogger{}
	var got int

	job := workerJobFunc[int](func(_ context.Context, cursor int) (int, int64, error) {
		got = cursor
		return 42, 1, nil
	})
	w := NewRatingSender("payments", nil, job, logger, WokerWithCursorConfig{})

	next, err := w.workWithCursor(context.Background(), nil)
	require.NoError(t, err)
	require.NotNil(t, next)
	assert.Equal(t, 42, *next)
	assert.Equal(t, 0, got)

	messages := logger.messages()
	assert.Contains(t, messages, "payments: cursor: <nil>")
	assert.Contains(t, messages, "payments: processed: 1")
}

func TestWorkerWithCursorWorkWithCursorLogsJobError(t *testing.T) {
	logger := &recordingLogger{}
	sentinel := errors.New("send failed")

	job := workerJobFunc[int](func(_ context.Context, _ int) (int, int64, error) {
		return 7, 0, sentinel
	})
	w := NewRatingSender("payments", nil, job, logger, WokerWithCursorConfig{})

	next, err := w.workWithCursor(context.Background(), nil)
	require.NoError(t, err)
	require.NotNil(t, next)
	assert.Equal(t, 7, *next)

	errs := logger.errors()
	require.Len(t, errs, 1)
	assert.ErrorIs(t, errs[0], sentinel)
	assert.Contains(t, errs[0].Error(), "payments")
	assert.Contains(t, errs[0].Error(), "send")
}

func TestWorkerWithCursorDoesNotLogJobErrorOnCancel(t *testing.T) {
	logger := &recordingLogger{}
	job := workerJobFunc[int](func(_ context.Context, _ int) (int, int64, error) {
		return 0, 0, errors.New("send failed")
	})
	w := NewRatingSender("payments", nil, job, logger, WokerWithCursorConfig{})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := w.workWithCursor(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, logger.errors())
}

func TestWorkerWithCursorSleepSkipsShortDuration(t *testing.T) {
	w := NewRatingSender[int]("payments", nil, nil, nil, WokerWithCursorConfig{
		SleepTo:          time.Hour,
		SleepMinDuration: 2 * time.Hour,
	})

	done := make(chan struct{})
	start := time.Now()
	go func() {
		w.sleep(context.Background(), 0)
		close(done)
	}()
	waitSignal(t, done, "sleep не завершился за отведённое время")
	assert.Less(t, time.Since(start), testWait)
}

func TestWorkerWithCursorSleepStopsOnContextCancel(t *testing.T) {
	w := NewRatingSender[int]("payments", nil, nil, nil, WokerWithCursorConfig{
		SleepTo:          time.Hour,
		SleepMinDuration: 0,
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan struct{})
	start := time.Now()
	go func() {
		w.sleep(ctx, 0)
		close(done)
	}()
	waitSignal(t, done, "sleep не завершился за отведённое время")
	assert.Less(t, time.Since(start), testWait)
}
