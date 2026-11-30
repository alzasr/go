package backgroundrunner

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrNilPolicy      = errors.New("backgroundrunner: policy must not be nil")
	ErrNilJob         = errors.New("backgroundrunner: job must not be nil")
	ErrEmptyName      = errors.New("backgroundrunner: name must not be empty")
	ErrAlreadyRunning = errors.New("backgroundrunner: job is already running")
	ErrJobNotFound    = errors.New("backgroundrunner: job not found")
)

// Runner запускает фоновые работы и следит за их выполнением.
type Runner struct {
	policy      Policy
	exit        func(int)
	stopTimeout time.Duration

	mu    sync.Mutex
	tasks map[string]*task
}

// task - запущенная работа и состояние её текущего выполнения.
type task struct {
	name     string
	job      Job
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	stopCh   chan struct{}
	stopOnce sync.Once
	stopping atomic.Bool
}

// NewRunner создаёт Runner с заданной политикой обработки ошибок.
func NewRunner(policy Policy, opts ...Option) (*Runner, error) {
	if policy == nil {
		return nil, ErrNilPolicy
	}

	settings := defaultSettings()
	for _, opt := range opts {
		if opt != nil {
			opt(&settings)
		}
	}

	return &Runner{
		policy:      policy,
		exit:        settings.exit,
		stopTimeout: settings.stopTimeout,
		tasks:       make(map[string]*task),
	}, nil
}

// Run запускает работу в отдельной горутине и сразу возвращает управление.
//
// Имя однозначно идентифицирует работу: пока работа с таким именем
// выполняется, повторный Run возвращает ErrAlreadyRunning. После завершения
// работы (успешного или после обработки ошибки политикой) имя можно
// использовать снова.
//
// Ошибки самой работы не возвращаются из Run: за них отвечает политика.
// Дождаться выполнения запущенных работ позволяет Wait.
func (r *Runner) Run(name string, job Job) error {
	if name == "" {
		return ErrEmptyName
	}
	if job == nil {
		return fmt.Errorf("%s: %w", name, ErrNilJob)
	}
	if jobFunc, ok := job.(JobFunc); ok && jobFunc == nil {
		return fmt.Errorf("%s: %w", name, ErrNilJob)
	}

	r.mu.Lock()
	if _, ok := r.tasks[name]; ok {
		r.mu.Unlock()
		return fmt.Errorf("%s: %w", name, ErrAlreadyRunning)
	}

	ctx, cancel := context.WithCancel(context.Background())
	t := &task{
		name:   name,
		job:    job,
		ctx:    ctx,
		cancel: cancel,
		done:   make(chan struct{}),
		stopCh: make(chan struct{}),
	}
	r.tasks[name] = t
	r.mu.Unlock()

	go r.supervise(t)

	return nil
}

// Stop останавливает работу с указанным именем и дожидается её завершения.
//
// Сначала вызывается Job.Stop, чтобы работа могла корректно завершить начатые
// операции. Job.Stop должен быстро вернуть управление: Runner не прерывает
// зависший Stop. Затем Runner ждёт завершения Run не дольше таймаута
// WithStopTimeout и только после его истечения отменяет контекст. Если работы с
// таким именем нет, возвращает ErrJobNotFound. Остановка через Stop не считается
// ошибкой работы, поэтому политика не применяется.
func (r *Runner) Stop(name string) error {
	if name == "" {
		return ErrEmptyName
	}

	t, err := r.lookup(name)
	if err != nil {
		return err
	}

	t.stop(r.stopTimeout)

	return nil
}

// StopAll останавливает все запущенные работы и дожидается их завершения.
// Для каждой работы сначала вызывается Job.Stop; контекст отменяется только
// после истечения таймаута WithStopTimeout. Job.Stop должен быстро вернуть
// управление. Повторный и конкурентный вызов безопасен.
func (r *Runner) StopAll() {
	tasks := r.snapshot()

	for _, t := range tasks {
		t.requestStop()
	}
	for _, t := range tasks {
		t.waitDone(r.stopTimeout)
	}
}

// Wait дожидается завершения работ, запущенных к моменту вызова. Работы,
// запущенные после начала Wait, в ожидание не попадают.
func (r *Runner) Wait() {
	for _, t := range r.snapshot() {
		<-t.done
	}
}

// IsRunning сообщает, выполняется ли сейчас работа с указанным именем.
func (r *Runner) IsRunning(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	_, ok := r.tasks[name]
	return ok
}

// supervise выполняет работу и применяет политику при каждой ошибке, пока
// работа не завершится успешно, политика не остановит её или не потребует
// выйти из процесса.
func (r *Runner) supervise(t *task) {
	defer func() {
		t.cancel()
		r.remove(t)
		close(t.done)
	}()

	for attempt := 1; ; attempt++ {
		if t.stopping.Load() || t.ctx.Err() != nil {
			return
		}

		err := runJob(t.job, t.ctx)
		if err == nil {
			return
		}
		if t.stopping.Load() || t.ctx.Err() != nil {
			// работу остановили через Stop/StopAll: политика не применяется
			return
		}

		action := r.policy.OnFailure(Failure{
			Name:    t.name,
			Err:     err,
			Attempt: attempt,
		})

		switch action.Kind {
		case ActionRestart:
			if !wait(t.ctx, t.stopCh, action.Delay) {
				return
			}
		case ActionExit:
			if t.stopping.Load() || t.ctx.Err() != nil {
				return
			}
			r.exit(action.ExitCode)
			return
		default:
			return
		}
	}
}

// runJob вызывает работу и превращает панику в ошибку, чтобы паника не
// обходила политику и не завершала процесс.
func runJob(job Job, ctx context.Context) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("backgroundrunner: job panic: %v", p)
		}
	}()

	return job.Run(ctx)
}

// wait приостанавливает выполнение на d. Возвращает false, если работа была
// остановлена во время ожидания.
func wait(ctx context.Context, stop <-chan struct{}, d time.Duration) bool {
	if d <= 0 {
		select {
		case <-ctx.Done():
			return false
		case <-stop:
			return false
		default:
			return true
		}
	}

	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	case <-stop:
		return false
	}
}

// stop запускает корректную остановку и ждёт завершения работы.
func (t *task) stop(timeout time.Duration) {
	t.requestStop()
	t.waitDone(timeout)
}

// requestStop сообщает работе о необходимости завершиться. Job.Stop
// вызывается до запуска ожидания, чтобы работа гарантированно успела получить
// сигнал. Метод Stop не должен блокировать: Runner не может прервать зависший
// Stop.
func (t *task) requestStop() {
	t.stopOnce.Do(func() {
		t.stopping.Store(true)
		close(t.stopCh)
		stopJob(t.job)
	})
}

// waitDone ждёт завершения работы. Если timeout истёк, отменяет контекст и
// дожидается завершения Run после отмены.
func (t *task) waitDone(timeout time.Duration) {
	select {
	case <-t.done:
		return
	default:
	}

	if timeout <= 0 {
		t.cancel()
		<-t.done
		return
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case <-t.done:
	case <-timer.C:
		t.cancel()
		<-t.done
	}
}

// stopJob вызывает Job.Stop, не позволяя панике в нём завершить процесс.
func stopJob(job Job) {
	defer func() {
		_ = recover()
	}()

	job.Stop()
}

func (r *Runner) lookup(name string) (*task, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	t, ok := r.tasks[name]
	if !ok {
		return nil, fmt.Errorf("%s: %w", name, ErrJobNotFound)
	}
	return t, nil
}

func (r *Runner) snapshot() []*task {
	r.mu.Lock()
	defer r.mu.Unlock()

	tasks := make([]*task, 0, len(r.tasks))
	for _, t := range r.tasks {
		tasks = append(tasks, t)
	}
	return tasks
}

func (r *Runner) remove(t *task) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.tasks[t.name] == t {
		delete(r.tasks, t.name)
	}
}
