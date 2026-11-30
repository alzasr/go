package backgroundrunner

import "time"

// Failure описывает один неуспешный запуск работы.
type Failure struct {
	// Name - имя работы, переданное в Runner.Run.
	Name string
	// Err - ошибка, которую вернула работа.
	Err error
	// Attempt - номер неуспешной попытки, начиная с 1.
	Attempt int
}

// ActionKind - действие, которое Runner выполняет после ошибки работы.
type ActionKind int

const (
	ActionStop    ActionKind = 1 // завершает работу; ошибка считается обработанной.
	ActionRestart ActionKind = 2 // запускает работу повторно.
	ActionExit    ActionKind = 3 // завершает процесс, вызывая функцию выхода Runner.
)

// Action - решение политики о дальнейших действиях.
type Action struct {
	Kind     ActionKind
	Delay    time.Duration
	ExitCode int
}

// Policy определяет, что делать, если работа завершилась с ошибкой.
//
// OnFailure вызывается в горутине, которая выполняет работу, после каждой
// неуспешной попытки. Политика должна быть безопасна для одновременного
// вызова из нескольких горутин: один Runner может обслуживать несколько работ.
type Policy interface {
	OnFailure(f Failure) Action
}
