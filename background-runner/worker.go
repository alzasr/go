package backgroundrunner

import (
	"context"
	"fmt"
	"sync"
	"time"
)

var _ Job = &WorkerWithCursor[struct{}]{}

type WorkerWithCursorLocker[T any] interface {
	WithLock(
		ctx context.Context,
		job func(
			ctx context.Context,
			cursor *T,
		) (*T, error),
	) error
}

type WorkerWithCursorJob[T any] interface {
	Do(ctx context.Context, cursor T) (T, int64, error)
}
type WokerWithCursorConfig struct {
	SleepIfLessThan  int64         // Итерация уснёт, еслии количество обработанных элементов меньше чем указано
	SleepTo          time.Duration // Если требуется уснуть, то будет спать SleepTo - уже потраченое в итерации время
	SleepMinDuration time.Duration // Не засыпать, если продожительсность сна, меньше чем SleepMinDuration
}

type WorkerWithCursor[T any] struct {
	name   string
	locker WorkerWithCursorLocker[T]
	job    WorkerWithCursorJob[T]
	logger Logger
	cfg    WokerWithCursorConfig

	mu     sync.Mutex
	done   chan struct{}
	cancel context.CancelFunc
}

// NewRatingSender создаёт WorkerWithCursor с указанными зависимостями и
// настройками. nil-логгер заменяется логгером, который ничего не делает.
func NewRatingSender[T any](
	name string,
	locker WorkerWithCursorLocker[T],
	job WorkerWithCursorJob[T],
	logger Logger,
	cfg WokerWithCursorConfig,
) *WorkerWithCursor[T] {
	if logger == nil {
		logger = noopLogger{}
	}

	return &WorkerWithCursor[T]{
		name:   name,
		locker: locker,
		job:    job,
		logger: logger,
		cfg:    cfg,
	}
}

func (rs *WorkerWithCursor[T]) Name() string {
	return rs.name
}

func (rs *WorkerWithCursor[T]) Run(ctx context.Context) error {
	rs.mu.Lock()
	if rs.done != nil {
		rs.mu.Unlock()
		return ErrAlreadyRunning
	}

	done := make(chan struct{})
	runCtx, cancel := context.WithCancel(ctx)
	rs.done = done
	rs.cancel = cancel
	rs.mu.Unlock()

	defer func() {
		rs.mu.Lock()
		if rs.done == done {
			rs.done = nil
			rs.cancel = nil
		}
		rs.mu.Unlock()
		cancel()
	}()

	for {
		rs.info("interation start")

		select {
		case <-runCtx.Done():
			rs.info("interation stop")
			return nil
		case <-done:
			rs.info("interation stop")
			return nil
		default:
			err := rs.locker.WithLock(runCtx, rs.workWithCursor)
			if err != nil {
				rs.info("interation stop")
				if ctx.Err() != nil || runCtx.Err() != nil {
					return nil
				}
				return fmt.Errorf("with lock: %w", err)
			}
		}

		rs.info("interation stop")
	}
}

// Stop потокобезопасен и идемпотентен. Он прерывает текущую операцию и
// заставляет Run вернуть управление.
func (rs *WorkerWithCursor[T]) Stop() {
	rs.mu.Lock()
	done := rs.done
	cancel := rs.cancel
	rs.done = nil
	rs.cancel = nil
	rs.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		close(done)
	}
}

func (rs *WorkerWithCursor[T]) workWithCursor(
	ctx context.Context,
	cursor *T,
) (*T, error) {
	rs.info(fmt.Sprintf("cursor: %v", cursor))

	startAt := time.Now()

	if cursor == nil {
		var t T
		cursor = &t // если первая итерация, то нулевой курсор
	}

	nextCursor, processed, err := rs.job.Do(ctx, *cursor)
	if err != nil && ctx.Err() == nil {
		rs.error(fmt.Errorf("send: %w", err))
	}

	rs.info(fmt.Sprintf("processed: %v", processed))

	if processed < rs.cfg.SleepIfLessThan {
		duration := time.Since(startAt)
		rs.sleep(ctx, duration)
	}

	return &nextCursor, nil
}

func (rs *WorkerWithCursor[T]) sleep(ctx context.Context, processedDration time.Duration) {
	sleepDuration := rs.cfg.SleepTo - processedDration
	rs.info(fmt.Sprintf("sleep for: %v", sleepDuration))

	if sleepDuration < rs.cfg.SleepMinDuration {
		return
	}

	ctx, cancel := context.WithTimeout(ctx, sleepDuration)
	defer cancel()

	<-ctx.Done()
}

func (rs *WorkerWithCursor[T]) info(msg string) {
	rs.logger.Info(fmt.Sprintf("%v: %v", rs.Name(), msg))
}

func (rs *WorkerWithCursor[T]) error(err error) {
	err = fmt.Errorf("%v: %w", rs.Name(), err)
	rs.logger.Error(err)
}
