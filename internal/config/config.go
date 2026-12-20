package config

import (
	"os"
	"strings"

	"github.com/go-playground/validator/v10"
	_ "github.com/joho/godotenv/autoload"
	"github.com/knadh/koanf/providers/env"
	"github.com/knadh/koanf/v2"
	"github.com/rs/zerolog"
)

type Config struct {
	Primary       Primary              `koanf:"primary" validate:"required"`
	Server        ServerConfig         `koanf:"server" validate:"required"`
	Database      DatabaseConfig       `koanf:"database" validate:"required"`
	Auth          AuthConfig           `koanf:"auth" validate:"required"`
	Redis         RedisConfig          `koanf:"redis" validate:"required"`
	Integration   IntegrationConfig    `koanf:"integration" validate:"required"`
	SMS           SMSConfig            `koanf:"sms"`
	Storage       StorageConfig        `koanf:"storage"`
	Observability *ObservabilityConfig `koanf:"observability"`
}

type Primary struct {
	Env string `koanf:"env" validate:"required"`
	// StorefrontURL (e.g. https://reet.in) is used for links in emails; empty sends no links.
	StorefrontURL string `koanf:"storefront_url"`
}

type ServerConfig struct {
	Port               string   `koanf:"port" validate:"required"`
	ReadTimeout        int      `koanf:"read_timeout" validate:"required"`
	WriteTimeout       int      `koanf:"write_timeout" validate:"required"`
	IdleTimeout        int      `koanf:"idle_timeout" validate:"required"`
	CORSAllowedOrigins []string `koanf:"cors_allowed_origins" validate:"required"`
}

type DatabaseConfig struct {
	Host            string `koanf:"host" validate:"required"`
	Port            int    `koanf:"port" validate:"required"`
	User            string `koanf:"user" validate:"required"`
	Password        string `koanf:"password"`
	Name            string `koanf:"name" validate:"required"`
	SSLMode         string `koanf:"ssl_mode" validate:"required"`
	MaxOpenConns    int    `koanf:"max_open_conns" validate:"required"`
	MaxIdleConns    int    `koanf:"max_idle_conns" validate:"required"`
	ConnMaxLifetime int    `koanf:"conn_max_lifetime" validate:"required"`
	ConnMaxIdleTime int    `koanf:"conn_max_idle_time" validate:"required"`
}
type RedisConfig struct {
	Address string `koanf:"address" validate:"required"`
}

type IntegrationConfig struct {
	ResendAPIKey string `koanf:"resend_api_key" validate:"required"`
	EmailFrom    string `koanf:"email_from" validate:"required"`
}

// SMSConfig holds MSG91 credentials. Empty AuthKey in env=local means SMS is only logged.
type SMSConfig struct {
	MSG91AuthKey  string `koanf:"msg91_auth_key"`
	SenderID      string `koanf:"sender_id"`
	OTPTemplateID string `koanf:"otp_template_id"`
	// OrderStatusTemplateID is a DLT template with variables order and status,
	// e.g. "Your Reet order ##order## is ##status##." Empty skips order SMS.
	OrderStatusTemplateID string `koanf:"order_status_template_id"`
	// Variables product and size, e.g. "##product## in size ##size## is back in stock at Reet."
	BackInStockTemplateID string `koanf:"back_in_stock_template_id"`
	// Variable items, e.g. "You left ##items## items in your Reet bag." Promotional: sent 10am to 9pm only.
	CartReminderTemplateID string `koanf:"cart_reminder_template_id"`
	// Variables ticket and status, e.g. "Your Reet complaint ##ticket## is ##status##."
	GrievanceTemplateID string `koanf:"grievance_template_id"`
}

// StorageConfig is any S3-compatible bucket (AWS S3 ap-south-1, Cloudflare R2, ...).
// Empty Bucket disables uploads.
type StorageConfig struct {
	Bucket          string `koanf:"bucket"`
	Region          string `koanf:"region"`
	Endpoint        string `koanf:"endpoint"` // set for R2/MinIO; empty for AWS
	AccessKeyID     string `koanf:"access_key_id"`
	SecretAccessKey string `koanf:"secret_access_key"`
	PublicBaseURL   string `koanf:"public_base_url"` // CDN or bucket URL that serves uploaded files
}

type AuthConfig struct {
	// SecretKey signs access tokens (HS256).
	SecretKey string `koanf:"secret_key" validate:"required,min=32"`
	// EncryptionKey is 64 hex chars (32 bytes) used for AES-GCM of TOTP secrets.
	EncryptionKey string `koanf:"encryption_key" validate:"required,len=64,hexadecimal"`
}

func LoadConfig() (*Config, error) {
	logger := zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr}).With().Timestamp().Logger()

	k := koanf.New(".")

	// REET_DATABASE.HOST and REET_DATABASE__HOST both set database.host: "__" is for places
	// that only allow letters, digits and underscores in variable names (Cloud Run, most shells).
	err := k.Load(env.Provider("REET_", ".", func(s string) string {
		return strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(s, "REET_"), "__", "."))
	}), nil)
	if err != nil {
		logger.Fatal().Err(err).Msg("could not load initial env variables")
	}

	mainConfig := &Config{}

	err = k.Unmarshal("", mainConfig)
	if err != nil {
		logger.Fatal().Err(err).Msg("could not unmarshal main config")
	}

	// Env values are plain strings, so "a,b" arrives as one element.
	var origins []string
	for _, o := range mainConfig.Server.CORSAllowedOrigins {
		origins = append(origins, strings.FieldsFunc(o, func(r rune) bool { return r == ',' || r == ' ' })...)
	}
	mainConfig.Server.CORSAllowedOrigins = origins

	validate := validator.New()

	err = validate.Struct(mainConfig)
	if err != nil {
		logger.Fatal().Err(err).Msg("config validation failed")
	}

	// Set default observability config if not provided
	if mainConfig.Observability == nil {
		mainConfig.Observability = DefaultObservabilityConfig()
	}

	// Override service name and environment from primary config
	mainConfig.Observability.ServiceName = "reet"
	mainConfig.Observability.Environment = mainConfig.Primary.Env

	// Validate observability config
	if err := mainConfig.Observability.Validate(); err != nil {
		logger.Fatal().Err(err).Msg("invalid observability config")
	}

	if mainConfig.Primary.Env != "local" && mainConfig.SMS.MSG91AuthKey == "" {
		logger.Fatal().Msg("sms.msg91_auth_key is required outside local env")
	}

	return mainConfig, nil
}
