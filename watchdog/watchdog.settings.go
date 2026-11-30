package watchdog

type watchdogSettings struct {
	name      string
	logger    Logger
	autoStart bool
}

func defaultSettings() watchdogSettings {
	return watchdogSettings{
		logger:    noopLogger{},
		autoStart: true,
	}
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

// WithAutoStart включает или отключает автоматический запуск watchdog при
// создании. По умолчанию автозапуск включён.
func WithAutoStart(enabled bool) Option {
	return func(s *watchdogSettings) {
		s.autoStart = enabled
	}
}
