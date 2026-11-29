package watchdog

type serviceOption func(*serviceSettings)

type serviceSettings struct {
	settings watchdogSettings
	byName   map[string]watchdogConfig
}

// watchdogConfig - настройки watchdog с конкретным именем.
type watchdogConfig struct {
	action    Action
	actionSet bool
	options   []Option
}

func defaultServiceConfig() serviceSettings {
	return serviceSettings{
		settings: defaultSettings(),
		byName:   make(map[string]watchdogConfig),
	}
}

// WithDefaultOptions задаёт опции, которые применяются ко всем watchdog
// сервиса. Если одна и та же настройка задана несколько раз, действует
// последняя опция.
func WithDefaultOptions(opts ...Option) serviceOption {
	return func(c *serviceSettings) {
		for _, opt := range opts {
			if opt != nil {
				opt(&c.settings)
			}
		}
	}
}

// WithWatchdogOptions задаёт дополнительные опции для watchdog с указанным
// именем. Они применяются поверх опций по умолчанию. Имя watchdog всегда
// равно ключу, под которым он создаётся в сервисе, поэтому опция WithName
// здесь не может его изменить.
func WithWatchdogOptions(name string, opts ...Option) serviceOption {
	return func(c *serviceSettings) {
		cfg := c.byName[name]
		cfg.options = append(cfg.options, nonNilOptions(opts)...)
		c.byName[name] = cfg
	}
}

// WithWatchdogAction задаёт action для watchdog с указанным именем. Он
// заменяет action по умолчанию, переданный в NewService. Если опция задана
// несколько раз для одного имени, действует последняя. nil-действие приводит
// к ошибке ErrNilAction при создании сервиса.
func WithWatchdogAction(name string, action Action) serviceOption {
	return func(c *serviceSettings) {
		cfg := c.byName[name]
		cfg.action = action
		cfg.actionSet = true
		c.byName[name] = cfg
	}
}

// nonNilOptions отбрасывает nil-опции, чтобы их не нужно было проверять при
// создании каждого watchdog.
func nonNilOptions(opts []Option) []Option {
	result := make([]Option, 0, len(opts))
	for _, opt := range opts {
		if opt != nil {
			result = append(result, opt)
		}
	}
	return result
}
