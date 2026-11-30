package backgroundrunner

import (
	"errors"
	"fmt"
)

// Logger принимает ошибки, которые политики записывают в журнал. Реализация
// должна быть безопасна для одновременного вызова из нескольких горутин.
type Logger interface {
	Error(err error)
}

// noopLogger - логгер по умолчанию: сообщения никуда не выводятся.
type noopLogger struct{}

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
