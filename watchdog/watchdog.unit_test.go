package watchdog

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// testTimeout - таймаут подконтрольной службы в тестах.
	testTimeout = 50 * time.Millisecond
	// testWait - максимальное время ожидания события в тесте.
	testWait = 5 * time.Second
)

// recorder - подконтрольное действие watchdog: запоминает моменты вызовов и
// сообщает о каждом вызове в канал.
type recorder struct {
	mu    sync.Mutex
	times []time.Time
	fired chan struct{}
}

func newRecorder() *recorder {
	return &recorder{fired: make(chan struct{}, 10)}
}

func (r *recorder) action() {
	r.mu.Lock()
	r.times = append(r.times, time.Now())
	r.mu.Unlock()
	r.fired <- struct{}{}
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.times)
}

// wait ожидает вызова действия не дольше d.
func (r *recorder) wait(t *testing.T, d time.Duration) bool {
	t.Helper()
	select {
	case <-r.fired:
		return true
	case <-time.After(d):
		return false
	}
}

// Уровни сообщений recordingLogger.
const (
	levelInfo  = "info"
	levelError = "error"
)

// logRecord - записанное логгером сообщение.
type logRecord struct {
	level   string
	message string
}

// recordingLogger - логгер, запоминающий сообщения watchdog.
type recordingLogger struct {
	mu      sync.Mutex
	records []logRecord
}

func (l *recordingLogger) Info(args ...any) {
	l.append(levelInfo, args...)
}

func (l *recordingLogger) Error(args ...any) {
	l.append(levelError, args...)
}

func (l *recordingLogger) append(level string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.records = append(l.records, logRecord{level: level, message: fmt.Sprint(args...)})
}

func (l *recordingLogger) messages() []logRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]logRecord(nil), l.records...)
}

// newTestWatchdog создаёт watchdog с тестовым таймаутом или прерывает тест.
// По умолчанию автозапуск отключён, чтобы тесты могли проверить Start/Stop;
// тесты автозапуска задают WithAutoStart(true).
func newTestWatchdog(t *testing.T, action Action, opts ...Option) *Watchdog {
	t.Helper()
	opts = append([]Option{WithAutoStart(false)}, opts...)
	w, err := NewWatchdog(testTimeout, action, opts...)
	require.NoError(t, err)
	return w
}

func TestWatchdogHeartbeatPreventsAction(t *testing.T) {
	rec := newRecorder()
	w := newTestWatchdog(t, rec.action)
	require.NoError(t, w.Start())
	defer w.Stop()

	// подтверждаем работоспособность заметно дольше исходного таймаута
	for i := 0; i < 10; i++ {
		w.Heartbeat()
		time.Sleep(testTimeout / 5)
	}

	assert.Zero(t, rec.count())
	assert.True(t, w.IsRunning())
}

func TestWatchdogFiresActionOnTimeout(t *testing.T) {
	rec := newRecorder()
	w := newTestWatchdog(t, rec.action)

	startAt := time.Now()
	require.NoError(t, w.Start())
	defer w.Stop()

	require.True(t, rec.wait(t, testWait))
	assert.GreaterOrEqual(t, time.Since(startAt), testTimeout)
	assert.False(t, w.IsRunning(), "после срабатывания контроль должен быть остановлен")
	assert.Equal(t, 1, rec.count())

	// действие выполняется только один раз
	time.Sleep(3 * testTimeout)
	assert.Equal(t, 1, rec.count())
}

func TestWatchdogHeartbeatResetsTimeout(t *testing.T) {
	rec := newRecorder()
	w := newTestWatchdog(t, rec.action)
	require.NoError(t, w.Start())
	defer w.Stop()

	// суммарно ждём вдвое дольше таймаута, но постоянно подтверждаем работу
	var lastBeat time.Time
	for i := 0; i < 4; i++ {
		lastBeat = time.Now()
		w.Heartbeat()
		time.Sleep(testTimeout / 2)
	}
	assert.Zero(t, rec.count(), "подтверждения должны продлевать таймаут")

	// прекращаем подтверждать - действие срабатывает через таймаут после
	// последнего подтверждения
	require.True(t, rec.wait(t, testWait))
	assert.GreaterOrEqual(t, time.Since(lastBeat), testTimeout)
	assert.Equal(t, 1, rec.count())
}

func TestWatchdogStopPreventsAction(t *testing.T) {
	rec := newRecorder()
	w := newTestWatchdog(t, rec.action)
	require.NoError(t, w.Start())

	w.Stop()
	assert.False(t, w.IsRunning())
	assert.False(t, rec.wait(t, 5*testTimeout), "после Stop действие не выполняется")
	assert.Zero(t, rec.count())

	assert.NotPanics(t, w.Stop, "повторный Stop безопасен")
}

func TestWatchdogStartTwice(t *testing.T) {
	w := newTestWatchdog(t, func() {})
	require.NoError(t, w.Start())
	defer w.Stop()

	assert.ErrorIs(t, w.Start(), ErrAlreadyRunning)

	// после Stop запуск снова возможен
	w.Stop()
	assert.NoError(t, w.Start())
}

func TestWatchdogRestartFromAction(t *testing.T) {
	rec := newRecorder()
	startErr := make(chan error, 1)

	var w *Watchdog
	w = newTestWatchdog(t, func() {
		rec.action()
		if rec.count() == 1 {
			// службу "перезапустили" - контроль нужно запустить снова
			startErr <- w.Start()
		}
	})

	require.NoError(t, w.Start())
	defer w.Stop()

	require.True(t, rec.wait(t, testWait))
	require.NoError(t, <-startErr, "из действия должен быть возможен повторный Start")

	// после перезапуска watchdog снова контролирует службу
	require.True(t, rec.wait(t, testWait))
	assert.Equal(t, 2, rec.count())
}

func TestWatchdogHeartbeatNeverBlocks(t *testing.T) {
	w := newTestWatchdog(t, func() {})
	beats := func() {
		for i := 0; i < 10000; i++ {
			w.Heartbeat()
		}
	}

	assertNotBlocked(t, beats, "watchdog не запущен - подтверждения игнорируются")

	require.NoError(t, w.Start())
	defer w.Stop()

	assertNotBlocked(t, beats, "канал подтверждений переполнен - подтверждения схлопываются")
}

// assertNotBlocked проверяет, что функция fn завершается за testWait.
func assertNotBlocked(t *testing.T, fn func(), msg string) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(testWait):
		t.Fatalf("%s: вызов заблокировался", msg)
	}
}

func TestWatchdogConcurrentHeartbeats(t *testing.T) {
	rec := newRecorder()
	w := newTestWatchdog(t, rec.action)
	require.NoError(t, w.Start())

	var wg sync.WaitGroup
	stopBeating := make(chan struct{})
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stopBeating:
					return
				default:
					w.Heartbeat()
				}
			}
		}()
	}

	time.Sleep(5 * testTimeout)
	close(stopBeating)
	wg.Wait()

	w.Stop()
	assert.Zero(t, rec.count(), "при постоянных подтверждениях действие не выполняется")
}

func TestNewWatchdogInvalidArgs(t *testing.T) {
	testCases := []struct {
		name    string
		timeout time.Duration
		action  Action
		wantErr error
	}{
		{"zero timeout", 0, func() {}, ErrInvalidTimeout},
		{"negative timeout", -time.Second, func() {}, ErrInvalidTimeout},
		{"nil action", testTimeout, nil, ErrNilAction},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w, err := NewWatchdog(tc.timeout, tc.action)
			assert.ErrorIs(t, err, tc.wantErr)
			assert.Nil(t, w, "при ошибке watchdog не создаётся")
		})
	}

	w, err := NewWatchdog(testTimeout, func() {}, WithAutoStart(false))
	assert.NoError(t, err)
	assert.NotNil(t, w)
}

func TestWatchdogAutoStartOnCreation(t *testing.T) {
	rec := newRecorder()
	w, err := NewWatchdog(testTimeout, rec.action)
	require.NoError(t, err)
	t.Cleanup(w.Stop)

	assert.True(t, w.IsRunning(), "watchdog запускается сразу при создании")
	require.True(t, rec.wait(t, testWait), "автозапущенный watchdog должен выполнить action")
}

func TestWatchdogAutoStartDisabled(t *testing.T) {
	rec := newRecorder()
	w, err := NewWatchdog(testTimeout, rec.action, WithAutoStart(false))
	require.NoError(t, err)
	t.Cleanup(w.Stop)

	assert.False(t, w.IsRunning())
	assert.False(t, rec.wait(t, 2*testTimeout), "без автозапуска действие не выполняется")

	require.NoError(t, w.Start())
	assert.True(t, w.IsRunning())
	require.True(t, rec.wait(t, testWait))
}

func TestWatchdogAutoStartEnabledByOption(t *testing.T) {
	// хелпер newTestWatchdog по умолчанию отключает автозапуск; опция должна
	// вернуть его обратно
	w := newTestWatchdog(t, func() {}, WithAutoStart(true))
	t.Cleanup(w.Stop)

	assert.True(t, w.IsRunning())
}

func TestNewWatchdogSettings(t *testing.T) {
	w := newTestWatchdog(t, func() {})
	assert.Empty(t, w.Name(), "по умолчанию название не задано")

	w = newTestWatchdog(t, func() {}, WithName("payments"))
	assert.Equal(t, "payments", w.Name())

	// nil-опции игнорируются, побеждает последняя заданная опция
	w = newTestWatchdog(t, func() {}, nil, WithName("billing"), WithName("billing-v2"))
	assert.Equal(t, "billing-v2", w.Name())
}

func TestWatchdogErrorContainsName(t *testing.T) {
	t.Run("название задано", func(t *testing.T) {
		w := newTestWatchdog(t, func() {}, WithName("payments"))
		require.NoError(t, w.Start())
		defer w.Stop()

		err := w.Start()
		require.ErrorIs(t, err, ErrAlreadyRunning)
		assert.EqualError(t, err, "payments: "+ErrAlreadyRunning.Error())
	})

	t.Run("название не задано", func(t *testing.T) {
		w := newTestWatchdog(t, func() {})
		require.NoError(t, w.Start())
		defer w.Stop()

		assert.EqualError(t, w.Start(), ErrAlreadyRunning.Error())
	})
}

func TestNewWatchdogDefaultLogger(t *testing.T) {
	w := newTestWatchdog(t, func() {})
	assert.IsType(t, noopLogger{}, w.settings.logger, "по умолчанию логгер ничего не делает")

	// nil-логгер не отключает логгер по умолчанию
	w = newTestWatchdog(t, func() {}, WithLogger(nil))
	assert.IsType(t, noopLogger{}, w.settings.logger)

	// nil-логгер не сбрасывает логгер, заданный ранее
	logger := &recordingLogger{}
	w = newTestWatchdog(t, func() {}, WithLogger(logger), WithLogger(nil))
	assert.Same(t, logger, w.settings.logger)

	w = newTestWatchdog(t, func() {}, WithLogger(logger))
	assert.Same(t, logger, w.settings.logger, "заданный логгер сохраняется в настройках")
}

func TestWatchdogLogsLifecycle(t *testing.T) {
	logger := &recordingLogger{}
	w := newTestWatchdog(t, func() {}, WithName("payments"), WithLogger(logger))

	require.NoError(t, w.Start())
	w.Stop()

	assert.Equal(t, []logRecord{
		{levelInfo, "payments: watchdog started"},
		{levelInfo, "payments: watchdog stopped"},
	}, logger.messages(), "запуск и остановка контроля пишутся на уровне Info")

	// повторный Stop ничего не пишет: контроль уже остановлен
	w.Stop()
	assert.Len(t, logger.messages(), 2)
}

func TestWatchdogLogsTimeout(t *testing.T) {
	rec := newRecorder()
	logger := &recordingLogger{}
	w := newTestWatchdog(t, rec.action, WithName("payments"), WithLogger(logger))

	require.NoError(t, w.Start())
	defer w.Stop()

	require.True(t, rec.wait(t, testWait), "watchdog должен сработать")

	records := logger.messages()
	require.Len(t, records, 2, "старт контроля и срабатывание")
	assert.Equal(t, logRecord{levelInfo, "payments: watchdog started"}, records[0])
	assert.Equal(t, levelError, records[1].level, "срабатывание пишется на уровне Error")
	assert.Contains(t, records[1].message, "payments: ")
	assert.Contains(t, records[1].message, "no heartbeat within")
}

func TestWatchdogDefaultLoggerSilent(t *testing.T) {
	// логгер по умолчанию ничего не делает: срабатывание проходит без паники
	rec := newRecorder()
	w := newTestWatchdog(t, rec.action)
	require.NoError(t, w.Start())
	defer w.Stop()

	require.True(t, rec.wait(t, testWait))
	assert.Equal(t, 1, rec.count())
}
