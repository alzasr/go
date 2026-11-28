package watchdog

type settings struct {
	Name   string
	Logger Logger
}

func defaultSettings() settings {
	return settings{Logger: noopLogger{}}
}

type Option func(*settings)

func WithName(name string) Option {
	return func(s *settings) {
		s.Name = name
	}
}

func WithLogger(logger Logger) Option {
	return func(s *settings) {
		// nil-логгер игнорируется и не сбрасывает ранее заданный
		if logger == nil {
			return
		}
		s.Logger = logger
	}
}
