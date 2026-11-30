package watchdog

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestService(t *testing.T, timeout time.Duration, action Action, opts ...serviceOption) *Service {
	t.Helper()

	// по умолчанию автозапуск отключён, чтобы тесты могли проверить Start/Stop;
	// тесты автозапуска задают WithAutoStart(true)
	opts = append([]serviceOption{WithDefaultOptions(WithAutoStart(false))}, opts...)

	svc, err := NewService(timeout, action, opts...)
	require.NoError(t, err)
	require.NotNil(t, svc)

	return svc
}

func TestNewServiceInvalidArgs(t *testing.T) {
	testCases := []struct {
		caseName string
		timeout  time.Duration
		action   Action
		opts     []serviceOption
		wantErr  error
	}{
		{"zero timeout", 0, func() {}, nil, ErrInvalidTimeout},
		{"negative timeout", -testTimeout, func() {}, nil, ErrInvalidTimeout},
		{"nil action", testTimeout, nil, nil, ErrNilAction},
		{
			"nil watchdog action",
			testTimeout,
			func() {},
			[]serviceOption{WithWatchdogAction("payments", nil)},
			ErrNilAction,
		},
		{
			"nil watchdog action after valid",
			testTimeout,
			func() {},
			[]serviceOption{
				WithWatchdogAction("payments", func() {}),
				WithWatchdogAction("payments", nil),
			},
			ErrNilAction,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.caseName, func(t *testing.T) {
			svc, err := NewService(tc.timeout, tc.action, tc.opts...)
			assert.ErrorIs(t, err, tc.wantErr)
			assert.Nil(t, svc)
		})
	}
}

func TestServiceGetOrCreate(t *testing.T) {
	rec := newRecorder()
	svc := newTestService(t, testTimeout, rec.action)

	w := svc.GetOrCreate("payments")
	require.NotNil(t, w)
	assert.Equal(t, "payments", w.Name())
	assert.False(t, w.IsRunning())

	// повторный запрос по тому же имени возвращает существующий экземпляр
	existing := svc.GetOrCreate("payments")
	assert.Same(t, w, existing)

	// для другого имени создаётся отдельный watchdog
	other := svc.GetOrCreate("billing")
	require.NotNil(t, other)
	assert.NotSame(t, w, other)
	assert.Equal(t, "billing", other.Name())
}

func TestServiceAutoStartOnCreate(t *testing.T) {
	rec := newRecorder()
	svc, err := NewService(testTimeout, rec.action)
	require.NoError(t, err)
	t.Cleanup(svc.StopAll)

	w := svc.GetOrCreate("payments")

	assert.True(t, w.IsRunning(), "watchdog запускается при создании")
	require.True(t, rec.wait(t, testWait), "автозапущенный watchdog должен выполнить action")
}

func TestServiceWatchdogAutoStartOptions(t *testing.T) {
	svc, err := NewService(testTimeout, func() {},
		WithWatchdogOptions("billing", WithAutoStart(false)),
	)
	require.NoError(t, err)
	t.Cleanup(svc.StopAll)

	payments := svc.GetOrCreate("payments")
	billing := svc.GetOrCreate("billing")

	assert.True(t, payments.IsRunning(), "по умолчанию watchdog запускается при создании")
	assert.False(t, billing.IsRunning(), "автозапуск можно отключить для конкретного имени")
}

func TestServiceGetOrCreateEmptyName(t *testing.T) {
	svc := newTestService(t, testTimeout, func() {})

	w := svc.GetOrCreate("")
	require.NotNil(t, w)
	assert.Empty(t, w.Name())
	assert.Same(t, w, svc.GetOrCreate(""))
}

func TestServiceConfiguredTimeoutAndAction(t *testing.T) {
	rec := newRecorder()
	svc := newTestService(t, testTimeout, rec.action)

	w := svc.GetOrCreate("payments")
	assert.Equal(t, testTimeout, w.timeout, "watchdog получает timeout из конструктора сервиса")

	require.NoError(t, w.Start())
	assert.True(t, rec.wait(t, testWait), "watchdog должен выполнить action из конструктора сервиса")
	assert.Equal(t, 1, rec.count())
}

func TestServiceWatchdogAction(t *testing.T) {
	defaultRec := newRecorder()
	paymentsRec := newRecorder()

	svc := newTestService(t, testTimeout, defaultRec.action,
		WithWatchdogAction("payments", paymentsRec.action),
	)

	payments := svc.GetOrCreate("payments")
	billing := svc.GetOrCreate("billing")

	require.NoError(t, payments.Start())
	assert.True(t, paymentsRec.wait(t, testWait), "payments должен выполнить свой action")
	assert.Equal(t, 1, paymentsRec.count())
	assert.Zero(t, defaultRec.count(), "action по умолчанию для payments не вызывается")

	require.NoError(t, billing.Start())
	assert.True(t, defaultRec.wait(t, testWait), "остальные watchdog используют action по умолчанию")
	assert.Equal(t, 1, defaultRec.count())
	assert.Equal(t, 1, paymentsRec.count())
}

func TestServiceWatchdogActionLastWins(t *testing.T) {
	firstRec := newRecorder()
	secondRec := newRecorder()

	svc := newTestService(t, testTimeout, func() {},
		WithWatchdogAction("payments", firstRec.action),
		WithWatchdogAction("payments", secondRec.action),
	)

	payments := svc.GetOrCreate("payments")
	require.NoError(t, payments.Start())
	assert.True(t, secondRec.wait(t, testWait), "действует последний action для имени")
	assert.Equal(t, 1, secondRec.count())
	assert.Zero(t, firstRec.count())
}

func TestServiceDefaultSettings(t *testing.T) {
	logger := &recordingLogger{}
	svc := newTestService(t, 10*testTimeout, func() {},
		WithDefaultOptions(WithName("ignored"), WithLogger(logger)),
	)

	payments := svc.GetOrCreate("payments")
	billing := svc.GetOrCreate("billing")

	assert.Same(t, logger, payments.settings.logger, "все watchdog получают логгер по умолчанию")
	assert.Same(t, logger, billing.settings.logger)

	require.NoError(t, payments.Start())
	payments.Stop()
	require.NoError(t, billing.Start())
	billing.Stop()

	assert.Equal(t, []logRecord{
		{levelInfo, "payments: watchdog started"},
		{levelInfo, "payments: watchdog stopped"},
		{levelInfo, "billing: watchdog started"},
		{levelInfo, "billing: watchdog stopped"},
	}, logger.messages())
}

func TestServiceDefaultNoopLogger(t *testing.T) {
	svc := newTestService(t, testTimeout, func() {})

	w := svc.GetOrCreate("payments")
	assert.IsType(t, noopLogger{}, w.settings.logger, "по умолчанию логгер ничего не делает")
}

func TestServiceWatchdogOptions(t *testing.T) {
	defaultsLogger := &recordingLogger{}
	paymentsLogger := &recordingLogger{}

	svc := newTestService(t, 10*testTimeout, func() {},
		nil, // nil-опции сервиса игнорируются
		WithWatchdogOptions("payments",
			nil,
			WithLogger(paymentsLogger),
			WithName("ignored"), // имя задаёт сервис
		),
		nil,
		WithDefaultOptions(nil, WithLogger(defaultsLogger)),
	)

	payments := svc.GetOrCreate("payments")
	billing := svc.GetOrCreate("billing")

	assert.Same(t, paymentsLogger, payments.settings.logger, "для payments задан отдельный логгер")
	assert.Same(t, defaultsLogger, billing.settings.logger, "остальные используют настройки по умолчанию")
	assert.Equal(t, "payments", payments.Name(), "имя задаётся сервисом")
	assert.Equal(t, "billing", billing.Name())

	require.NoError(t, payments.Start())
	payments.Stop()
	assert.Len(t, paymentsLogger.messages(), 2, "сообщения payments идут в отдельный логгер")
	assert.Empty(t, defaultsLogger.messages())
}

func TestServiceOptionsLastWins(t *testing.T) {
	defaultsFirst := &recordingLogger{}
	defaultsSecond := &recordingLogger{}
	namedFirst := &recordingLogger{}
	namedSecond := &recordingLogger{}

	svc := newTestService(t, testTimeout, func() {},
		WithDefaultOptions(WithLogger(defaultsFirst)),
		WithWatchdogOptions("payments", WithLogger(namedFirst)),
		WithDefaultOptions(WithLogger(defaultsSecond)),
		WithWatchdogOptions("payments", WithLogger(namedSecond)),
	)

	payments := svc.GetOrCreate("payments")
	billing := svc.GetOrCreate("billing")

	assert.Same(t, namedSecond, payments.settings.logger, "действует последняя опция для имени")
	assert.Same(t, defaultsSecond, billing.settings.logger, "действует последняя опция по умолчанию")
}

func TestServiceStopAll(t *testing.T) {
	rec := newRecorder()
	svc := newTestService(t, 3*testTimeout, rec.action)

	assert.NotPanics(t, svc.StopAll, "StopAll без watchdog безопасен")

	payments := svc.GetOrCreate("payments")
	billing := svc.GetOrCreate("billing")

	require.NoError(t, payments.Start())
	require.NoError(t, billing.Start())

	svc.StopAll()

	assert.False(t, payments.IsRunning())
	assert.False(t, billing.IsRunning())
	assert.False(t, rec.wait(t, 4*testTimeout), "после StopAll действие не выполняется")
	assert.Zero(t, rec.count())

	assert.NotPanics(t, svc.StopAll, "повторный StopAll безопасен")

	// watchdog остаются в сервисе, поэтому их можно запустить снова
	again := svc.GetOrCreate("payments")
	assert.Same(t, payments, again)
	require.NoError(t, payments.Start())
	payments.Stop()
}

func TestServiceConcurrentGetOrCreate(t *testing.T) {
	const goroutines = 32

	svc := newTestService(t, testTimeout, func() {})

	var wg sync.WaitGroup
	results := make(chan *Watchdog, goroutines)

	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- svc.GetOrCreate("payments")
		}()
	}
	wg.Wait()
	close(results)

	var first *Watchdog
	for w := range results {
		require.NotNil(t, w)
		if first == nil {
			first = w
			continue
		}
		assert.Same(t, first, w, "для одного имени должен создаваться один watchdog")
	}
	require.NotNil(t, first)
	assert.Equal(t, "payments", first.Name())
}
