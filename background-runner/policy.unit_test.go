package backgroundrunner

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLogPolicy(t *testing.T) {
	logger := &recordingLogger{}
	r := newTestRunner(t, NewLogPolicy(logger))

	sentinel := errors.New("boom")
	var attempts atomic.Int32

	require.NoError(t, r.Run("payments", JobFunc(func(context.Context) error {
		attempts.Add(1)
		return sentinel
	})))
	r.Wait()

	assert.EqualValues(t, 1, attempts.Load(), "политика логирования не перезапускает работу")

	errs := logger.errors()
	require.Len(t, errs, 1)
	assert.ErrorIs(t, errs[0], sentinel)
	assert.Contains(t, errs[0].Error(), "payments")
	assert.Contains(t, errs[0].Error(), "attempt 1")
	assert.False(t, r.IsRunning("payments"))
}

func TestLogPolicyNilLogger(t *testing.T) {
	policy := NewLogPolicy(nil)

	var action Action
	assert.NotPanics(t, func() {
		action = policy.OnFailure(Failure{
			Name:    "payments",
			Err:     errors.New("boom"),
			Attempt: 1,
		})
	})
	assert.Equal(t, ActionStop, action.Kind)
}

func TestRestartPolicyRetriesUntilSuccess(t *testing.T) {
	r := newTestRunner(t, NewRestartPolicy(0, 0, nil))

	var attempts atomic.Int32
	require.NoError(t, r.Run("payments", JobFunc(func(context.Context) error {
		if attempts.Add(1) < 3 {
			return errors.New("boom")
		}
		return nil
	})))
	r.Wait()

	assert.EqualValues(t, 3, attempts.Load(), "работа должна выполняться до первого успеха")
	assert.False(t, r.IsRunning("payments"))
}

func TestRestartPolicyMaxRestarts(t *testing.T) {
	r := newTestRunner(t, NewRestartPolicy(2, 0, nil))

	var attempts atomic.Int32
	require.NoError(t, r.Run("payments", JobFunc(func(context.Context) error {
		attempts.Add(1)
		return errors.New("boom")
	})))
	r.Wait()

	assert.EqualValues(t, 3, attempts.Load(), "первый запуск и два перезапуска")
}

func TestRestartPolicyAction(t *testing.T) {
	policy := NewRestartPolicy(2, time.Second, nil)

	assert.Equal(t, Action{Kind: ActionRestart, Delay: time.Second}, policy.OnFailure(Failure{Attempt: 1}))
	assert.Equal(t, Action{Kind: ActionRestart, Delay: time.Second}, policy.OnFailure(Failure{Attempt: 2}))
	assert.Equal(t, Action{Kind: ActionStop}, policy.OnFailure(Failure{Attempt: 3}))
}

func TestRestartPolicyLogsFailure(t *testing.T) {
	logger := &recordingLogger{}
	policy := NewRestartPolicy(1, 0, logger)
	sentinel := errors.New("boom")

	action := policy.OnFailure(Failure{Name: "payments", Err: sentinel, Attempt: 1})
	assert.Equal(t, ActionRestart, action.Kind)

	action = policy.OnFailure(Failure{Name: "payments", Err: sentinel, Attempt: 2})
	assert.Equal(t, ActionStop, action.Kind)

	errs := logger.errors()
	require.Len(t, errs, 2)
	for _, err := range errs {
		assert.ErrorIs(t, err, sentinel)
		assert.Contains(t, err.Error(), "payments")
	}
	assert.Contains(t, errs[0].Error(), "attempt 1")
	assert.Contains(t, errs[1].Error(), "attempt 2")
}

func TestRestartPolicyNilLogger(t *testing.T) {
	policy := NewRestartPolicy(0, 0, nil)

	assert.NotPanics(t, func() {
		policy.OnFailure(Failure{Name: "payments", Err: errors.New("boom"), Attempt: 1})
	})
}

func TestRestartPolicyUnlimited(t *testing.T) {
	policy := NewRestartPolicy(-1, -time.Second, nil)

	assert.Equal(t, Action{Kind: ActionRestart}, policy.OnFailure(Failure{Attempt: 1000}),
		"отрицательные значения означают неограниченные перезапуски без паузы")
}

func TestExitPolicy(t *testing.T) {
	exited := make(chan int, 1)
	r := newTestRunner(t, NewExitPolicy(42), WithExitFunc(func(code int) {
		exited <- code
	}))

	var attempts atomic.Int32
	require.NoError(t, r.Run("payments", JobFunc(func(context.Context) error {
		attempts.Add(1)
		return errors.New("boom")
	})))
	r.Wait()

	assert.EqualValues(t, 1, attempts.Load(), "политика выхода не перезапускает работу")

	select {
	case code := <-exited:
		assert.Equal(t, 42, code)
	case <-time.After(testWait):
		t.Fatal("функция выхода должна быть вызвана")
	}

	assert.False(t, r.IsRunning("payments"))
}

func TestExitPolicyAction(t *testing.T) {
	assert.Equal(t, Action{Kind: ActionExit, ExitCode: 7}, NewExitPolicy(7).OnFailure(Failure{}))
}

func TestRunnerFailureDetails(t *testing.T) {
	policy := &recordingPolicy{action: Action{Kind: ActionStop}}
	r := newTestRunner(t, policy)

	sentinel := errors.New("boom")
	require.NoError(t, r.Run("payments", JobFunc(func(context.Context) error {
		return sentinel
	})))
	r.Wait()

	records := policy.records()
	require.Len(t, records, 1)
	assert.Equal(t, "payments", records[0].Name)
	assert.Equal(t, 1, records[0].Attempt)
	assert.ErrorIs(t, records[0].Err, sentinel)
}

func TestJobFuncNil(t *testing.T) {
	var job JobFunc
	assert.ErrorIs(t, job.Run(context.Background()), ErrNilJob)
}
