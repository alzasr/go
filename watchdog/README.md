# WATCHDOG

Библиотека для контроля работоспособности службы.

Подконтрольная служба должна регулярно подтверждать, что работает штатно — вызывать
метод `Heartbeat`. Если очередное подтверждение не поступило за заданный таймаут,
watchdog выполняет действие `action`: например, завершает программу или
перезапускает зависшую службу.

Один `Watchdog` контролирует одну службу. `Service` управляет набором
watchdog: создаёт их по имени и останавливает все сразу.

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
defer w.Stop()

for {
	// ... полезная работа службы
	w.Heartbeat() // подтверждаем, что служба работает штатно
}
```

`NewWatchdog` сразу запускает контроль. Чтобы создать watchdog без запуска,
передайте `watchdog.WithAutoStart(false)` и вызовите `Start` вручную.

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

## Сервис watchdog

`Service` управляет набором watchdog: по имени возвращает уже созданный
watchdog или создаёт и сразу запускает новый, а также останавливает все сразу.
У всех watchdog сервиса общий `timeout` и общий `action` по умолчанию; настройки
и action конкретного watchdog можно переопределить в конструкторе сервиса.

Отдельную конфигурацию для конкретного имени задают опциями
`WithWatchdogOptions` и `WithWatchdogAction`:

```go
svc, err := watchdog.NewService(5*time.Second, restartWatchdog,
	// настройки по умолчанию для всех watchdog
	watchdog.WithDefaultOptions(watchdog.WithLogger(logger)),
	// отдельный логгер только для payments
	watchdog.WithWatchdogOptions("payments", watchdog.WithLogger(paymentsLogger)),
	// отдельный action только для payments
	watchdog.WithWatchdogAction("payments", restartPayments),
)
if err != nil {
	log.Fatal(err)
}

payments := svc.GetOrCreate("payments")
billing := svc.GetOrCreate("billing")

// watchdog уже запущены: GetOrCreate создаёт их с автозапуском
payments.Heartbeat()
billing.Heartbeat()

defer svc.StopAll() // останавливает все watchdog сервиса
```

* `NewService` проверяет `timeout` и `action` и возвращает `ErrInvalidTimeout`
  или `ErrNilAction`, поэтому `GetOrCreate(name)` не возвращает ошибок.
* `GetOrCreate` принимает только имя и возвращает один и тот же `*Watchdog`
  для одного имени. Пустое имя — обычный ключ: создаётся watchdog без названия.
* Новый watchdog запускается автоматически. Отключить автозапуск можно опцией
  `WithAutoStart(false)`: глобально — через
  `WithDefaultOptions(WithAutoStart(false))`, для отдельного имени — через
  `WithWatchdogOptions(name, WithAutoStart(false))`.
* Все watchdog сервиса используют общий `timeout` и `action` по умолчанию,
  заданные в `NewService`. Для конкретного имени action переопределяется
  опцией `WithWatchdogAction`, а настройки — опцией `WithWatchdogOptions`.
* `WithWatchdogAction(name, action)` заменяет action по умолчанию для
  указанного имени; если опция задана несколько раз, действует последняя.
  `nil`-action приводит к `ErrNilAction` при создании сервиса.
* Имя watchdog — ключ в сервисе: опция `WithName` в настройках сервиса не может
  его изменить.
* `WithDefaultOptions` задаёт настройки всех watchdog, а
  `WithWatchdogOptions(name, ...)` — дополнительные настройки только для
  указанного имени. nil-опции игнорируются; если настройка задана несколько
  раз, действует последняя.
* `StopAll` останавливает все watchdog и дожидается завершения их служебных
  горутин. Watchdog остаются в сервисе, поэтому после `StopAll` их можно снова
  запустить через `Start`. Повторный и конкурентный вызов безопасен.
* Сервис безопасен для одновременного использования из нескольких горутин: для
  одного имени всегда создаётся один watchdog.

## Поведение

* По умолчанию watchdog запускается сразу при создании (`NewWatchdog` или
  `GetOrCreate`). Опция `WithAutoStart(false)` создаёт watchdog остановленным;
  запустить его можно методом `Start`.
* Таймаут отсчитывается от запуска контроля (автоматического или через `Start`)
  и заново — от каждого подтверждения `Heartbeat`.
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

Настройки задаются опциями в конструкторе. По умолчанию название не задано,
логгер ничего не делает, а watchdog запускается автоматически при создании.

В `Service` настройки задаются опциями `WithDefaultOptions` и
`WithWatchdogOptions`, а название watchdog всегда равно имени, под которым он
создан в сервисе. `timeout` задаётся аргументом `NewService` и общий для всех
watchdog, а `action` можно переопределить для конкретного имени опцией
`WithWatchdogAction`.

| Опция | Настройка | По умолчанию |
| --- | --- | --- |
| `WithName(name)` | название подконтрольной службы | не задано |
| `WithLogger(logger)` | логгер сообщений watchdog (`nil` игнорируется) | логгер, который ничего не делает |
| `WithAutoStart(enabled)` | автоматический запуск watchdog при создании | `true` |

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
| `NewWatchdog(timeout, action, opts ...Option) (*Watchdog, error)` | создание и запуск watchdog; `ErrInvalidTimeout` при `timeout <= 0`, `ErrNilAction` при `action == nil` |
| `WithName(name) Option` | настройка: название подконтрольной службы |
| `WithLogger(logger) Option` | настройка: логгер сообщений watchdog |
| `WithAutoStart(enabled) Option` | настройка: запускать watchdog сразу при создании (`true` по умолчанию) |
| `Name() string` | название подконтрольной службы, заданное опцией |
| `Start() error` | запуск контроля; при автозапуске вызывать не нужно, при повторном вызове — `ErrAlreadyRunning` |
| `Heartbeat()` | подтверждение работоспособности службы, не блокирует |
| `Stop()` | остановка контроля, ожидание завершения служебной горутины |
| `IsRunning() bool` | контролируется ли служба в данный момент |
| `NewService(timeout, action, opts ...serviceOption) (*Service, error)` | создание сервиса watchdog; `ErrInvalidTimeout` при `timeout <= 0`, `ErrNilAction` при `action == nil` (в том числе для именованного action) |
| `WithDefaultOptions(opts ...Option) serviceOption` | настройки watchdog по умолчанию для всех |
| `WithWatchdogOptions(name, opts ...Option) serviceOption` | дополнительные настройки watchdog с указанным именем |
| `WithWatchdogAction(name, action) serviceOption` | action для watchdog с указанным именем; заменяет action по умолчанию |
| `(*Service).GetOrCreate(name) *Watchdog` | получить существующий или создать и запустить новый watchdog; ошибок не возвращает |
| `(*Service).StopAll()` | остановить все watchdog сервиса |

## Ошибки

| Ошибка | Когда возвращается |
| --- | --- |
| `ErrInvalidTimeout` | `timeout` не положительный (при создании watchdog или сервиса) |
| `ErrNilAction` | `action` равен `nil` в `NewWatchdog`, `NewService` или `WithWatchdogAction` |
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

