package config

import (
	"fmt"
	"time"

	"github.com/caarlos0/env/v11"

	"github.com/orfeo42/lunch-notification/internal/schedule"
)

type Config struct {
	RunAt                 schedule.Clock `env:"RUN_AT"                  envDefault:"20:00"`
	Timezone              time.Location  `env:"TIMEZONE"                envDefault:"Europe/Rome"`
	Source                string         `env:"SOURCE"                  envDefault:"menu"`
	Tasks                 string         `env:"TASKS"                   envDefault:"gtasks"`
	MenuURL               string         `env:"MENU_URL"`
	MenuTokenURL          string         `env:"MENU_TOKEN_URL"`
	MenuClientID          string         `env:"MENU_CLIENT_ID"`
	MenuClientSecret      string         `env:"MENU_CLIENT_SECRET"`
	TasklistID            string         `env:"TASKLIST_ID"             envDefault:"@default"`
	GoogleCredentialsFile string         `env:"GOOGLE_CREDENTIALS_FILE" envDefault:"/data/credentials.json"`
	GoogleTokenFile       string         `env:"GOOGLE_TOKEN_FILE"       envDefault:"/data/token.json"`
}

func Load() (Config, error) {
	cfg, err := env.ParseAs[Config]()
	if err != nil {
		return Config{}, fmt.Errorf("parse env config: %w", err)
	}
	return cfg, nil
}
