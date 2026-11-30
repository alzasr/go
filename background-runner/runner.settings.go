package backgroundrunner

import (
	"os"
	"time"
)

// DefaultStopTimeout - время по умолчанию, в течение которого Runner ждёт
// завершения работы после вызова Job.Stop, прежде чем отменить контекст.
const DefaultStopTimeout = 30 * time.Second

type settings struct {
	exit        func(int)
	stopTimeout time.Duration
}

func defaultSettings() settings {
	return settings{
		exit:        os.Exit,
		stopTimeout: DefaultStopTimeout,
	}
}

// Option - настройка Runner.
type Option func(*settings)

// WithExitFunc задаёт функцию выхода, которую Runner вызывает при действии
// ActionExit. По умолчанию используется os.Exit. nil-функция игнорируется.
func WithExitFunc(exit func(code int)) Option {
	return func(s *settings) {
		if exit == nil {
			return
		}
		s.exit = exit
	}
}

// WithStopTimeout задаёт максимальное время ожидания завершения работы после
// вызова Job.Stop. Если работа не завершилась за это время, Runner отменяет её
// контекст. По умолчанию используется DefaultStopTimeout.
//
// Значение timeout <= 0 означает, что после вызова Job.Stop контекст
// отменяется сразу, без ожидания.
func WithStopTimeout(timeout time.Duration) Option {
	return func(s *settings) {
		if timeout < 0 {
			timeout = 0
		} 
		s.stopTimeout = timeout
	}
}
