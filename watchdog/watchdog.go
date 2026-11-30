package watchdog

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrAlreadyRunning = errors.New("watchdog: already running")
	ErrInvalidTimeout = errors.New("watchdog: timeout must be positive")
	ErrNilAction      = errors.New("watchdog: action must not be nil")
	ErrTimeoutIsOver  = errors.New("watchdog: timeout is over")
)

type Watchdog struct {
	timeout  time.Duration
	action   Action
	settings watchdogSettings

	beats atomic.Pointer[chan struct{}]

	mu   sync.Mutex
	stop chan struct{} // закрывается в Stop, nil если watchdog не запущен
	done chan struct{} // закрывается по завершении служебной горутины
}

// NewWatchdog создаёт watchdog и, если автозапуск не отключён, сразу
// запускает контроль.
func NewWatchdog(timeout time.Duration, action Action, opts ...Option) (*Watchdog, error) {
	if timeout <= 0 {
		return nil, ErrInvalidTimeout
	}
	if action == nil {
		return nil, ErrNilAction
	}

	settings := defaultSettings()
	for _, opt := range opts {
		if opt != nil {
			opt(&settings)
		}
	}

	w := newWatchdog(timeout, action, settings)
	if settings.autoStart {
		if err := w.Start(); err != nil {
			return nil, err
		}
	}

	return w, nil
}

// newWatchdog создаёт watchdog из уже проверенных параметров и настроек.
func newWatchdog(timeout time.Duration, action Action, settings watchdogSettings) *Watchdog {
	return &Watchdog{
		timeout:  timeout,
		action:   action,
		settings: settings,
	}
}

func (w *Watchdog) Name() string {
	return w.settings.name
}

func (w *Watchdog) Start() error {
	w.mu.Lock()
	if w.stop != nil {
		w.mu.Unlock()
		return w.wrapErr(ErrAlreadyRunning)
	}
	beats := make(chan struct{}, 1)
	w.stop = make(chan struct{})
	w.done = make(chan struct{})
	w.beats.Store(&beats)
	go w.watch(beats, w.stop, w.done)
	w.mu.Unlock()

	w.info("watchdog started")
	return nil
}

func (w *Watchdog) Heartbeat() {
	beats := w.beats.Load()
	if beats == nil {
		return
	}
	select {
	case *beats <- struct{}{}:
	default:
		// предыдущее подтверждение ещё не обработано, повторять его не нужно
	}
}

func (w *Watchdog) Stop() {
	w.mu.Lock()
	stop, done := w.stop, w.done
	if stop == nil {
		w.mu.Unlock()
		return
	}
	w.stop, w.done = nil, nil
	close(stop)
	w.mu.Unlock()

	<-done

	w.info("watchdog stopped")
}

func (w *Watchdog) IsRunning() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stop != nil
}

func (w *Watchdog) watch(beats chan struct{}, stop, done chan struct{}) {
	defer close(done)

	timer := time.NewTimer(w.timeout)
	defer timer.Stop()

	for {
		select {
		case <-beats:
			timer.Reset(w.timeout)
		case <-stop:
			return
		case <-timer.C:
			err := fmt.Errorf("no heartbeat within %s, running action: %w", w.timeout, ErrTimeoutIsOver)
			w.error(err)
			w.reset(done)
			w.action()
			return
		}
	}
}

func (w *Watchdog) reset(done chan struct{}) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.done == done {
		w.stop, w.done = nil, nil
	}
}

func (w *Watchdog) wrapErr(err error) error {
	if w.Name() == "" {
		return err
	}
	return fmt.Errorf("%s: %w", w.Name(), err)
}

func (w *Watchdog) info(msg string) {
	if w.Name() != "" {
		msg = fmt.Sprintf("%s: %s", w.Name(), msg)
	}
	w.settings.logger.Info(msg)
}

func (w *Watchdog) error(err error) {
	err = w.wrapErr(err)
	w.settings.logger.Error(err)
}
