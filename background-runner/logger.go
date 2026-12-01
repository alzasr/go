package backgroundrunner

import (
	"errors"
	"fmt"
)

// Logger принимает сообщения, которые политики и WorkerWithCursor записывают в
// журнал. Реализация должна быть безопасна для одновременного вызова из
// нескольких горутин.
type Logger interface {
	Info(msg string)
	Error(err error)
}

// noopLogger - логгер по умолчанию: сообщения никуда не выводятся.
type noopLogger struct{}

func (noopLogger) Info(string) {}

func (noopLogger) Error(error) {}

// logFailure записывает ошибку работы в логгер в едином для политик формате.
func logFailure(logger Logger, f Failure) {
	if logger == nil {
		logger = noopLogger{}
	}

	err := f.Err
	if err == nil {
		err = errors.New("background job failed")
	}

	logger.Error(fmt.Errorf(
		"%s: background job failed on attempt %d: %w",
		f.Name,
		f.Attempt,
		err,
	))
}
