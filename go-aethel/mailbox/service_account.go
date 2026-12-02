package mailbox

import (
	"encoding/json"
	"errors"
	"net/mail"
	"os"
	"regexp"
	"strings"

	"go-aethel/security"
)

const passwordSecretID = "mail-account-password"

var hostPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

func (s *Service) LoadConfig() (Config, error) {
	if s == nil || s.vault == nil {
		return Config{}, errors.New("mail service unavailable")
	}
	data, _, err := security.ReadSealedFile(s.configPath)
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if json.Unmarshal(data, &cfg) != nil {
		return Config{}, errors.New("mail configuration is invalid")
	}
	if err := validateConfig(cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (s *Service) SaveConfig(cfg Config, password string) error {
	if s == nil || s.vault == nil {
		return errors.New("mail service unavailable")
	}
	if err := validateConfig(cfg); err != nil {
		return err
	}
	if password != "" {
		if len(password) < 8 || len(password) > 1024 {
			return errors.New("mail password length is invalid")
		}
		if err := s.vault.Add(security.SecretItem{
			ID: passwordSecretID, Service: "mail", Type: "password", Token: password,
			AllowedActions: []string{"imap.read", "smtp.send"},
			AllowedTargets: []string{cfg.IMAPHost, cfg.SMTPHost}, RequiresApproval: true,
			RotationHint: "Rotate when the provider reports a credential event.",
		}); err != nil {
			return err
		}
	} else if _, err := s.vault.GetToken(passwordSecretID); err != nil {
		return errors.New("mail password is required for initial setup")
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return errors.New("mail configuration could not be encoded")
	}
	return security.WriteSealedFile(s.configPath, data)
}

func (s *Service) DeleteConfig() error {
	if s == nil || s.vault == nil {
		return errors.New("mail service unavailable")
	}
	if err := s.vault.Delete(passwordSecretID); err != nil && !strings.Contains(err.Error(), "not found") {
		return err
	}
	if err := os.Remove(s.configPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (s *Service) credentials() (Config, string, error) {
	cfg, err := s.LoadConfig()
	if err != nil || !cfg.Enabled {
		return Config{}, "", errors.New("mail account is not configured and enabled")
	}
	password, err := s.vault.GetToken(passwordSecretID)
	if err != nil || password == "" {
		return Config{}, "", errors.New("mail credential is unavailable")
	}
	return cfg, password, nil
}

func validateConfig(cfg Config) error {
	if !cfg.Enabled {
		return errors.New("mail configuration must be enabled")
	}
	address, err := mail.ParseAddress(strings.TrimSpace(cfg.Email))
	if err != nil || address.Address != strings.TrimSpace(cfg.Email) {
		return errors.New("mail address is invalid")
	}
	if len(cfg.DisplayName) > 120 || hasHeaderBreak(cfg.DisplayName) || len(cfg.Username) < 1 || len(cfg.Username) > 320 || hasHeaderBreak(cfg.Username) {
		return errors.New("mail identity is invalid")
	}
	if !validHost(cfg.IMAPHost) || !validHost(cfg.SMTPHost) {
		return errors.New("mail server host is invalid")
	}
	if cfg.IMAPPort < 1 || cfg.IMAPPort > 65535 || cfg.SMTPPort < 1 || cfg.SMTPPort > 65535 {
		return errors.New("mail server port is invalid")
	}
	if cfg.SMTPSecurity != "tls" && cfg.SMTPSecurity != "starttls" {
		return errors.New("SMTP security must be tls or starttls")
	}
	return nil
}

func validHost(host string) bool {
	host = strings.TrimSpace(host)
	return len(host) <= 253 && hostPattern.MatchString(host) && !strings.Contains(host, "..")
}
