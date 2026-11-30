package backgroundrunner

type ExitPolicy struct {
	code int
}

// NewExitPolicy создаёт политику выхода с указанным кодом завершения.
// Код передаётся функции выхода Runner (по умолчанию os.Exit).
func NewExitPolicy(code int) *ExitPolicy {
	return &ExitPolicy{code: code}
}

func (p *ExitPolicy) OnFailure(Failure) Action {
	return Action{Kind: ActionExit, ExitCode: p.code}
}
