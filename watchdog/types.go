package watchdog

type Action func()

type Logger interface {
	Info(args ...any)
	Error(args ...any)
}
