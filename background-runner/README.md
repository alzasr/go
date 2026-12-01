# BACKGROUND-RUNNER

Библиотека для управления фоновыми задачами.

`Runner` запускает работы в отдельных горутинах, дожидается их завершения и
применяет политику, если работа завершилась с ошибкой. Успешным считается
завершение, при котором `Job.Run` вернула `nil`.

При остановке `Runner` сначала вызывает `Job.Stop`, чтобы работа могла
завершить начатые операции, и только если она не завершилась за отведённый
grace-период, отменяет контекст.

Имя однозначно идентифицирует работу в рамках одного `Runner`: его использует
`Run` для запуска, `Stop` для остановки и `IsRunning` для проверки состояния.

## Использование

```go
package main

import (
	"context"
	"log"
	"sync"
	"time"

	backgroundrunner "github.com/alzasr/go/background-runner"
)

// stdLogger адаптирует стандартный логгер к интерфейсу Logger.
type stdLogger struct{ l *log.Logger }

func (s stdLogger) Info(msg string) {
	s.l.Print("INFO: ", msg)
}

func (s stdLogger) Error(err error) {
	s.l.Print("ERROR: ", err)
}

// paymentsJob умеет корректно завершить текущую операцию по Stop.
type paymentsJob struct {
	stop     chan struct{}
	stopOnce sync.Once
}

func newPaymentsJob() *paymentsJob {
	return &paymentsJob{stop: make(chan struct{})}
}

func (j *paymentsJob) Run(ctx context.Context) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-j.stop:
			// завершить текущую операцию и выйти
			return nil
		case <-ctx.Done():
			// аварийное завершение, если grace-период истёк
			return ctx.Err()
		case <-ticker.C:
			// полезная работа
		}
	}
}

func (j *paymentsJob) Stop() {
	j.stopOnce.Do(func() {
		close(j.stop)
	})
}

func main() {
	runner, err := backgroundrunner.NewRunner(
		backgroundrunner.NewLogPolicy(stdLogger{log.Default()}),
		backgroundrunner.WithStopTimeout(10*time.Second),
	)
	if err != nil {
		log.Fatal(err)
	}

	if err := runner.Run("payments", newPaymentsJob()); err != nil {
		log.Fatal(err)
	}

	// ... приложение работает

	if err := runner.Stop("payments"); err != nil {
		log.Print(err)
	}
	runner.Wait()
}
```

`Run` не блокирует вызывающую горутину: работа запускается в фоне, а `Wait`
дожидается завершения всех работ, запущенных к моменту его вызова.

При `Stop` сначала вызывается `paymentsJob.Stop`. У работы есть 10 секунд,
чтобы завершить текущую операцию. Если она не успеет, `Runner` отменит
контекст, и `Run` вернёт `ctx.Err()`.

## Работа (Job)

```go
type Job interface {
	Run(ctx context.Context) error
	Stop()
}
```

* `Run` выполняется до завершения работы, получения сигнала от `Stop` или
  отмены контекста.
* При `Stop`/`StopAll` `Runner` сначала вызывает `Job.Stop`, чтобы работа могла
  корректно завершить начатые операции. Затем `Runner` ждёт завершения `Run`
  не дольше `WithStopTimeout` (по умолчанию `DefaultStopTimeout` — 30 секунд).
* Если `Run` не завершилась за grace-период, `Runner` отменяет переданный
  контекст. Поэтому `Run` должна возвращать управление как по сигналу `Stop`,
  так и после закрытия `ctx.Done()`.
* `Stop` вызывается одновременно с `Run`, поэтому он должен быть безопасен для
  такого вызова. Обычно `Stop` только сигнализирует работе о необходимости
  завершиться и быстро возвращает управление. `Runner` не прерывает зависший
  `Stop`: если он не вернётся, `Runner.Stop` тоже будет ждать.
* `Runner` вызывает `Stop` один раз за запуск работы, но сам `Stop` лучше делать
  идемпотентным.
* `nil` означает успешное завершение работы.
* Любая ошибка передаётся политике. Если ошибка возникла уже после запроса
  остановки, политика не применяется: это ожидаемая остановка, а не сбой.
* Паника внутри `Job.Run` превращается в ошибку и также обрабатывается
  политикой.

Для удобства есть адаптер `JobFunc`:

```go
job := backgroundrunner.JobFunc(func(ctx context.Context) error {
	// ...
	return nil
})
```

`JobFunc.Stop` ничего не делает, поэтому такая работа останавливается только
отменой контекста после истечения `WithStopTimeout`. Если нужна корректная
остановка, реализуйте `Job` с собственным `Stop` (как в примере выше) либо
используйте `WithStopTimeout(0)`, чтобы отменить контекст сразу после вызова
`Job.Stop`.

## Политики

Политика задаётся при создании `Runner`:

```go
runner, err := backgroundrunner.NewRunner(policy)
```

Интерфейс политики:

```go
type Policy interface {
	OnFailure(f Failure) Action
}
```

`Failure` содержит имя работы, ошибку и номер неуспешной попытки (считая с 1).
`Action` определяет, что сделать дальше:

| `Action.Kind` | Действие |
| --- | --- |
| `ActionStop` | завершить работу, ошибка считается обработанной |
| `ActionRestart` | запустить работу снова; `Action.Delay` задаёт паузу |
| `ActionExit` | завершить процесс с кодом `Action.ExitCode` |

Политика вызывается в горутине работы после каждой неуспешной попытки, поэтому
она должна быть безопасна для одновременного использования несколькими
работами.

### Логирование

```go
runner, err := backgroundrunner.NewRunner(
	backgroundrunner.NewLogPolicy(logger),
)
```

`LogPolicy` записывает ошибку в логгер через `Logger.Error(err)`. Сообщение
содержит имя работы и номер попытки, а исходная ошибка обёрнута через `%w` и
доступна через `errors.Is`/`errors.As`. После логирования работа завершается
(`ActionStop`), перезапуска нет. `nil`-логгер заменяется логгером, который
ничего не делает.

Интерфейс логгера:

```go
type Logger interface {
	Info(msg string)
	Error(err error)
}
```

`WorkerWithCursor` использует `Info` для сообщений о ходе обработки и `Error`
для ошибок работы. `LogPolicy` и `RestartPolicy` используют только `Error`.

### Перезапуск

```go
// не более 5 перезапусков с паузой 2 секунды
runner, err := backgroundrunner.NewRunner(
	backgroundrunner.NewRestartPolicy(5, 2*time.Second, logger),
)
```

`RestartPolicy` возвращает `ActionRestart`, пока не исчерпан лимит
перезапусков, затем — `ActionStop`. `maxRestarts <= 0` означает неограниченное
количество перезапусков, `delay <= 0` — перезапуск без паузы. Пауза прерывается
через `Stop`/`StopAll`.

Каждая ошибка записывается в переданный `Logger` в том же формате, что и у
`LogPolicy`: имя работы, номер попытки и исходная ошибка. `nil`-логгер
заменяется логгером, который ничего не делает.

### Выход

```go
runner, err := backgroundrunner.NewRunner(
	backgroundrunner.NewExitPolicy(1),
)
```

`ExitPolicy` возвращает `ActionExit` с заданным кодом. По умолчанию `Runner`
вызывает `os.Exit`, то есть процесс завершается. Для тестов или собственной
обработки завершения функцию выхода можно подменить:

```go
runner, err := backgroundrunner.NewRunner(
	backgroundrunner.NewExitPolicy(1),
	backgroundrunner.WithExitFunc(func(code int) {
		// своя обработка завершения
	}),
)
```

`WithExitFunc(nil)` игнорируется.

## Поведение

* `Run` не блокирует вызывающую горутину и возвращает только ошибки запуска:
  пустое имя (`ErrEmptyName`), `nil`-работа (`ErrNilJob`) или уже выполняющаяся
  работа с таким именем (`ErrAlreadyRunning`). Ошибки самой работы из `Run` не
  возвращаются — их обрабатывает политика.
* Каждая работа выполняется в своей горутине. `Runner` ждёт её завершения и при
  ошибке применяет политику, поэтому `Runner` одновременно «запускает и ждёт»
  фоновые задачи.
* `Wait` дожидается завершения работ, запущенных к моменту вызова. Работы,
  запущенные после начала `Wait`, в это ожидание не попадают; при необходимости
  вызовите `Wait` повторно.
* После успешного завершения или завершения по политике работа удаляется из
  `Runner`, и её имя можно использовать снова.
* `Stop` сначала вызывает `Job.Stop`, затем ждёт завершения работы не дольше
  `WithStopTimeout`. Если работа не завершилась за это время, контекст
  отменяется, и `Stop` ждёт завершения после отмены. Остановка через `Stop` не
  является ошибкой работы, поэтому политика не применяется. Если работы с таким
  именем нет, возвращается `ErrJobNotFound`.
* `StopAll` делает то же самое для всех запущенных работ: сначала вызывает
  `Job.Stop` у каждой, затем ждёт завершения каждой не дольше `WithStopTimeout`.
  Повторный и конкурентный вызов безопасен.
* `Run`, `Stop`, `StopAll`, `Wait` и `IsRunning` безопасны для одновременного
  вызова из нескольких горутин. Для одного имени всегда запускается не более
  одной работы.
* Номер попытки в `Failure` начинается с 1 для каждого вызова `Run` и
  увеличивается при каждом перезапуске. После успешного выполнения работа
  завершается, и следующая попытка будет только после нового вызова `Run`.
* Если работа вернула ошибку после запроса остановки через `Stop`/`StopAll`,
  политика не вызывается, даже если контекст ещё не был отменён. Это ожидаемая
  остановка, а не сбой.
* Паника внутри `Job.Run` перехватывается и передаётся политике как ошибка вида
  `backgroundrunner: job panic: ...`.
* `ActionExit` вызывает функцию выхода `Runner` (по умолчанию `os.Exit`).
  Стандартный `os.Exit` не возвращает управление, поэтому при нём процесс
  завершается сразу. Если функция выхода подменена и возвращает управление,
  работа считается завершённой.

## API

| Метод или функция | Назначение |
| --- | --- |
| `NewRunner(policy Policy, opts ...Option) (*Runner, error)` | создание `Runner`; `ErrNilPolicy` при `policy == nil` |
| `(*Runner).Run(name string, job Job) error` | запуск работы в фоне; ошибки запуска |
| `(*Runner).Wait()` | дождаться работ, запущенных к моменту вызова |
| `(*Runner).Stop(name string) error` | вызвать `Job.Stop`, дождаться завершения или отменить контекст по таймауту |
| `(*Runner).StopAll()` | корректно остановить все работы и дождаться их завершения |
| `(*Runner).IsRunning(name string) bool` | выполняется ли работа с указанным именем |
| `WithExitFunc(exit func(code int)) Option` | подменить функцию выхода (по умолчанию `os.Exit`) |
| `WithStopTimeout(timeout time.Duration) Option` | задать grace-период после `Job.Stop` (по умолчанию `DefaultStopTimeout`) |
| `DefaultStopTimeout` | grace-период по умолчанию — 30 секунд |
| `NewLogPolicy(logger Logger) *LogPolicy` | политика логирования и остановки |
| `NewRestartPolicy(maxRestarts int, delay time.Duration, logger Logger) *RestartPolicy` | политика перезапуска с логированием ошибок |
| `NewExitPolicy(code int) *ExitPolicy` | политика завершения процесса |
| `JobFunc` | адаптер функции к интерфейсу `Job`; `Stop` ничего не делает |

## Ошибки

| Ошибка | Когда возвращается |
| --- | --- |
| `ErrNilPolicy` | в `NewRunner` передана `nil`-политика |
| `ErrNilJob` | в `Run` передана `nil`-работа или `nil` `JobFunc` |
| `ErrEmptyName` | в `Run` или `Stop` передано пустое имя |
| `ErrAlreadyRunning` | работа с таким именем уже выполняется |
| `ErrJobNotFound` | `Stop` вызван для работы, которой нет в `Runner` |

Ошибки запуска и остановки проверяются через `errors.Is`:

```go
err := runner.Run("payments", job)
switch {
case errors.Is(err, backgroundrunner.ErrAlreadyRunning):
	log.Print("работа уже выполняется")
case errors.Is(err, backgroundrunner.ErrNilJob):
	log.Print("не передана работа")
case err != nil:
	log.Fatal(err)
}

if err := runner.Stop("payments"); errors.Is(err, backgroundrunner.ErrJobNotFound) {
	log.Print("работа уже завершилась")
}
```

Ошибки самих работ в `Run` не возвращаются. Для политики логирования они
попадают в `Logger`, для политики перезапуска — логируются и используются для
повторного запуска, для политики выхода — приводят к завершению процесса.

