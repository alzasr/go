package watchdog

import (
	"sync"
	"time"
)

type Service struct {
	mu        sync.Mutex
	timeout   time.Duration
	action    Action
	settings  serviceSettings
	watchdogs map[string]*Watchdog
}

func NewService(timeout time.Duration, action Action, opts ...serviceOption) (*Service, error) {
	if timeout <= 0 {
		return nil, ErrInvalidTimeout
	}
	if action == nil {
		return nil, ErrNilAction
	}

	cfg := defaultServiceConfig()
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	for _, wc := range cfg.byName {
		if wc.actionSet && wc.action == nil {
			return nil, ErrNilAction
		}
	}

	return &Service{
		timeout:   timeout,
		action:    action,
		settings:  cfg,
		watchdogs: make(map[string]*Watchdog),
	}, nil
}

func (s *Service) GetOrCreate(name string) *Watchdog {
	s.mu.Lock()
	defer s.mu.Unlock()

	if w, ok := s.watchdogs[name]; ok {
		return w
	}

	cfg := s.settings.byName[name]
	settings := s.settings.settings
	for _, opt := range cfg.options {
		if opt != nil {
			opt(&settings)
		}
	}
	// имя задаёт сервис: опции watchdog не могут его переопределить
	settings.name = name

	action := s.action
	if cfg.action != nil {
		action = cfg.action
	}

	w := newWatchdog(s.timeout, action, settings)
	s.watchdogs[name] = w
	if settings.autoStart {
		// новый watchdog ещё не запущен, поэтому Start не может вернуть ошибку
		_ = w.Start()
	}

	return w
}

func (s *Service) StopAll() {
	s.mu.Lock()
	watchdogs := make([]*Watchdog, 0, len(s.watchdogs))
	for _, w := range s.watchdogs {
		watchdogs = append(watchdogs, w)
	}
	s.mu.Unlock()

	for _, w := range watchdogs {
		w.Stop()
	}
}
