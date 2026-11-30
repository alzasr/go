package backgroundrunner

// LogPolicy логирует ошибку работы и завершает её.
type LogPolicy struct {
	logger Logger
}

func NewLogPolicy(logger Logger) *LogPolicy {
	if logger == nil {
		logger = noopLogger{}
	}
	return &LogPolicy{logger: logger}
}

func (p *LogPolicy) OnFailure(f Failure) Action {
	logFailure(p.logger, f)

	return Action{Kind: ActionStop}
}
