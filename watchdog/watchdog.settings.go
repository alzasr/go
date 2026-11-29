package watchdog

type watchdogSettings struct {
	name   string
	logger Logger
}

func defaultSettings() watchdogSettings {
	return watchdogSettings{logger: noopLogger{}}
}

type Option func(*watchdogSettings)

func WithName(name string) Option {
	return func(s *watchdogSettings) {
		s.name = name
	}
}

func WithLogger(logger Logger) Option {
	return func(s *watchdogSettings) {
		// nil-логгер игнорируется и не сбрасывает ранее заданный
		if logger == nil {
			return
		}
		s.logger = logger
	}
}
