# WATCHDOG

Библиотека для контроля работоспособности службы.

Подконтрольная служба должна регулярно подтверждать, что работает штатно — вызывать
метод `Heartbeat`. Если очередное подтверждение не поступило за заданный таймаут,
watchdog выполняет действие `action`: например, завершает программу или
перезапускает зависшую службу.

Один `Watchdog` контролирует одну службу.

## Использование

Завершение программы при зависании:

```go
w, err := watchdog.NewWatchdog(5*time.Second, func() {
	log.Print("служба не отвечает")
	os.Exit(1)
}, watchdog.WithName("payments"))
if err != nil {
	log.Fatal(err)
}
if err := w.Start(); err != nil {
	log.Fatal(err)
}
defer w.Stop()

for {
	// ... полезная работа службы
	w.Heartbeat() // подтверждаем, что служба работает штатно
}
```

Перезапуск службы: после срабатывания контроль останавливается, поэтому действие
может само запустить его заново:

```go
var w *watchdog.Watchdog
w, err := watchdog.NewWatchdog(5*time.Second, func() {
	restartService() // перезапуск зависшей службы
	if err := w.Start(); err != nil { // продолжаем контроль
		log.Print(err)
	}
}, watchdog.WithName("payments"))
if err != nil {
	log.Fatal(err)
}
```

## Поведение

* Таймаут отсчитывается от запуска `Start` и заново — от каждого подтверждения
  `Heartbeat`.
* Действие выполняется ровно один раз: если служба не подтвердила
  работоспособность, текущий запуск останавливается и вызывается `action`. Для
  продолжения контроля нужно вызвать `Start` снова — это можно сделать прямо в
  действии (см. пример выше).
* `Heartbeat` не блокирует вызывающую горутину и безопасен для вызова из
  нескольких горутин: подтверждения, пришедшие до обработки предыдущего,
  схлопываются в одно. Подтверждения, отправленные, когда watchdog не запущен,
  игнорируются.
* `Stop` останавливает контроль и дожидается завершения служебной горутины;
  повторный вызов безопасен. После `Stop` действие не выполняется.
* Для каждого запуска используется свой канал подтверждений, поэтому
  «просроченные» подтверждения предыдущего запуска не продлевают таймаут нового.
* Логгер получает сообщение уровня `Info` при запуске и остановке контроля и
  уровня `Error` при срабатывании; по умолчанию логгер ничего не делает.

## Настройки

Настройки задаются опциями в конструкторе. По умолчанию название не задано, а
логгер ничего не делает.

| Опция | Настройка | По умолчанию |
| --- | --- | --- |
| `WithName(name)` | `Settings.Name` — название подконтрольной службы | не задано |
| `WithLogger(logger)` | `Settings.Logger` — логгер сообщений watchdog (`nil` игнорируется) | логгер, который ничего не делает |

Название попадает в текст ошибок и сообщений логгера (например,
`payments: watchdog: already running`) и доступно через `Watchdog.Name`:

```go
w, err := watchdog.NewWatchdog(5*time.Second, restart, watchdog.WithName("payments"))
if err != nil {
	log.Fatal(err)
}
log.Printf("%s: контроль запущен", w.Name())
```

Логгер принимается по интерфейсу `watchdog.Logger` с двумя уровнями:

```go
type Logger interface {
	Info(args ...any)
	Error(args ...any)
}
```

Watchdog передаёт в логгер уже готовое сообщение. Сообщения о запуске и
остановке контроля пишутся на уровне `Info`, о срабатывании — на уровне
`Error`. Готового адаптера над стандартным логгером нет, но он пишется в
несколько строк:

```go
type stdLogger struct{ l *log.Logger }

func (s stdLogger) Info(args ...any) {
	s.l.Print(append([]any{"INFO: "}, args...)...)
}

func (s stdLogger) Error(args ...any) {
	s.l.Print(append([]any{"ERROR: "}, args...)...)
}

w, err := watchdog.NewWatchdog(5*time.Second, restart,
	watchdog.WithName("payments"),
	watchdog.WithLogger(stdLogger{log.Default()}),
)
if err != nil {
	log.Fatal(err)
}
// при срабатывании в лог попадёт:
// ERROR: payments: no heartbeat within 5s, running action: watchdog: timeout is over
```

`slog.Logger` напрямую не подходит: его методы `Info` и `Error` первым
аргументом принимают строку, а не произвольный набор аргументов, поэтому
нужен адаптер.

`nil`-опции и `nil`-логгер игнорируются, поэтому набор опций можно собирать
динамически; если одна и та же настройка задана несколько раз, действует
последняя опция.

## API

| Метод | Назначение |
| --- | --- |
| `NewWatchdog(timeout, action, opts ...Option) (*Watchdog, error)` | создание watchdog; `ErrInvalidTimeout` при `timeout <= 0`, `ErrNilAction` при `action == nil` |
| `WithName(name) Option` | настройка: название подконтрольной службы |
| `WithLogger(logger) Option` | настройка: логгер сообщений watchdog |
| `Name() string` | название подконтрольной службы, заданное опцией |
| `Start() error` | запуск контроля, при повторном вызове — `ErrAlreadyRunning` |
| `Heartbeat()` | подтверждение работоспособности службы, не блокирует |
| `Stop()` | остановка контроля, ожидание завершения служебной горутины |
| `IsRunning() bool` | контролируется ли служба в данный момент |

## Ошибки

| Ошибка | Когда возвращается |
| --- | --- |
| `ErrInvalidTimeout` | `timeout` не положительный (при создании) |
| `ErrNilAction` | `action` равен `nil` (при создании) |
| `ErrAlreadyRunning` | повторный `Start` без предварительного `Stop` |

`ErrTimeoutIsOver` не возвращается методами watchdog: при срабатывании в него
оборачивается ошибка `no heartbeat within ...`, которая передаётся логгеру на
уровне `Error`.

Ошибки создания проверяются через `errors.Is`:

```go
w, err := watchdog.NewWatchdog(0, restart)
if errors.Is(err, watchdog.ErrInvalidTimeout) {
	log.Fatal("таймаут должен быть положительным")
}
```

