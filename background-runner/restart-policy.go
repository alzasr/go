package backgroundrunner

import "time"

// RestartPolicy перезапускает работу после каждой ошибки.
type RestartPolicy struct {
	maxRestarts int
	delay       time.Duration
	logger      Logger
}

// NewRestartPolicy создаёт политику перезапуска.
//
// maxRestarts - максимальное количество перезапусков; 0 или отрицательное
// значение означает неограниченное количество перезапусков. delay - пауза
// перед каждым перезапуском; отрицательное значение приводится к нулю.
// Каждая ошибка записывается в logger; nil-логгер заменяется логгером, который
// ничего не делает.
func NewRestartPolicy(maxRestarts int, delay time.Duration, logger Logger) *RestartPolicy {
	if maxRestarts < 0 {
		maxRestarts = 0
	}
	if delay < 0 {
		delay = 0
	}
	if logger == nil {
		logger = noopLogger{}
	}

	return &RestartPolicy{
		maxRestarts: maxRestarts,
		delay:       delay,
		logger:      logger,
	}
}

// OnFailure логирует ошибку и возвращает ActionRestart, пока лимит
// перезапусков не исчерпан, иначе - ActionStop.
func (p *RestartPolicy) OnFailure(f Failure) Action {
	logFailure(p.logger, f)

	if p.maxRestarts > 0 && f.Attempt > p.maxRestarts {
		return Action{Kind: ActionStop}
	}

	return Action{Kind: ActionRestart, Delay: p.delay}
}
