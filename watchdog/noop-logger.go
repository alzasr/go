package watchdog

// noopLogger - логгер по умолчанию: сообщения watchdog никуда не выводятся.
type noopLogger struct{}

func (noopLogger) Info(...any)  {}
func (noopLogger) Error(...any) {}
