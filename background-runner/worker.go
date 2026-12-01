package backgroundrunner

import (
	"context"
	"fmt"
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
	done   chan (struct{})
}

func NewRatingSender[T any](
	name string,
	locker WorkerWithCursorLocker[T],
	job WorkerWithCursorJob[T],
	logger Logger,
	cfg WokerWithCursorConfig,
) *WorkerWithCursor[T] {
	return &WorkerWithCursor[T]{
		name,
		locker,
		job,
		logger,
		cfg,
		nil,
	}
}

func (rs *WorkerWithCursor[T]) Name() string {
	return rs.name
}

func (rs *WorkerWithCursor[T]) Run(ctx context.Context) error {
	if rs.done != nil {
		return ErrAlreadyRunning
	}

	done := make(chan (struct{}))
	rs.done = done

	for {
		rs.info("interation start")

		select {
		case <-ctx.Done():
		case <-done:
			return nil
		default:
			err := rs.locker.WithLock(ctx, rs.workWithCursor)
			if err != nil {
				return fmt.Errorf("with lock: %w", err)
			}
		}

		rs.info("interation stop")
	}
}

// Stop не потокобезопасно.
func (rs *WorkerWithCursor[T]) Stop() {
	done := rs.done
	rs.done = nil
	close(done)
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
	if err != nil {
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
