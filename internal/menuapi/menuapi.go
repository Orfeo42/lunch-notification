package menuapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"

	"github.com/orfeo42/lunch-notification/internal/meal"
	"github.com/orfeo42/lunch-notification/internal/reminder"
)

type sentinelError string

func (e sentinelError) Error() string { return string(e) }

const (
	ErrMissingURL         sentinelError = "missing menu url"
	ErrInvalidURL         sentinelError = "invalid menu url"
	ErrTransport          sentinelError = "menu api transport failure"
	ErrMissingTokenURL    sentinelError = "missing menu token url"
	ErrInvalidTokenURL    sentinelError = "invalid menu token url"
	ErrMissingCredentials sentinelError = "missing menu client id or secret"
	ErrDayNotInWeek       sentinelError = "day not found in saved week"
)

const (
	weeksPath  = "menu/settimane"
	daysInWeek = 7
)

type StatusError struct {
	Code int
}

func (e *StatusError) Error() string { return "unexpected status" }

type Config struct {
	BaseURL      string
	TokenURL     string
	ClientID     string
	ClientSecret string
}

type Source struct {
	client *http.Client
	tokens oauth2.TokenSource
	cfg    Config
}

var _ reminder.PlanSource = (*Source)(nil)

type weekSummary struct {
	Start string `json:"data_inizio"`
}

type presence struct {
	Day    string `json:"giorno"`
	Moment string `json:"momento"`
	People int    `json:"persone"`
}

type dish struct {
	Name string `json:"nome"`
}

type dayTable struct {
	Lunch  []dish `json:"pranzo"`
	Dinner []dish `json:"cena"`
}

type week struct {
	Presences []presence          `json:"presenze"`
	Table     map[string]dayTable `json:"tabella"`
}

func New(ctx context.Context, client *http.Client, cfg Config) (*Source, error) {
	if cfg.BaseURL == "" {
		return nil, ErrMissingURL
	}
	if !isHTTPURL(cfg.BaseURL) {
		return nil, ErrInvalidURL
	}
	if cfg.TokenURL == "" {
		return nil, ErrMissingTokenURL
	}
	if !isHTTPURL(cfg.TokenURL) {
		return nil, ErrInvalidTokenURL
	}
	if cfg.ClientID == "" || cfg.ClientSecret == "" {
		return nil, ErrMissingCredentials
	}
	credentials := clientcredentials.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		TokenURL:     cfg.TokenURL,
		AuthStyle:    oauth2.AuthStyleInHeader,
	}
	tokens := credentials.TokenSource(context.WithValue(ctx, oauth2.HTTPClient, client))
	return &Source{client: client, tokens: tokens, cfg: cfg}, nil
}

func isHTTPURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != ""
}

func (s *Source) DayPlan(ctx context.Context, day time.Time) (meal.DayPlan, error) {
	date := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)

	start, err := s.weekStart(ctx, date)
	if err != nil {
		return meal.DayPlan{}, fmt.Errorf("find saved week: %w", err)
	}
	if start.IsZero() {
		slog.InfoContext(ctx, "no saved week covers the day", slog.String("day", date.Format(time.DateOnly)))
		return meal.DayPlan{Day: day}, nil
	}

	meals, err := s.meals(ctx, start, date.Weekday())
	if err != nil {
		return meal.DayPlan{}, fmt.Errorf("load week %s: %w", start.Format(time.DateOnly), err)
	}
	return meal.DayPlan{Day: day, Meals: meals}, nil
}

func (s *Source) weekStart(ctx context.Context, date time.Time) (time.Time, error) {
	endpoint, err := url.JoinPath(s.cfg.BaseURL, weeksPath)
	if err != nil {
		return time.Time{}, fmt.Errorf("build week list url: %w", err)
	}
	body, err := s.get(ctx, endpoint)
	if err != nil {
		return time.Time{}, err
	}
	var weeks []weekSummary
	if err := json.Unmarshal(body, &weeks); err != nil {
		return time.Time{}, fmt.Errorf("decode week list: %w", err)
	}

	var latest time.Time
	for _, w := range weeks {
		start, err := time.Parse(time.DateOnly, w.Start)
		if err != nil {
			return time.Time{}, fmt.Errorf("parse week start: %w", err)
		}
		covers := !date.Before(start) && date.Before(start.AddDate(0, 0, daysInWeek))
		if covers && start.After(latest) {
			latest = start
		}
	}
	return latest, nil
}

func (s *Source) meals(ctx context.Context, start time.Time, weekday time.Weekday) ([]meal.Meal, error) {
	endpoint, err := url.JoinPath(s.cfg.BaseURL, weeksPath, url.PathEscape(start.Format(time.DateOnly)))
	if err != nil {
		return nil, fmt.Errorf("build week url: %w", err)
	}
	body, err := s.get(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	var saved week
	if err := json.Unmarshal(body, &saved); err != nil {
		return nil, fmt.Errorf("decode week: %w", err)
	}

	key := []string{"domenica", "lunedi", "martedi", "mercoledi", "giovedi", "venerdi", "sabato"}[weekday]
	table, ok := saved.Table[key]
	if !ok {
		return nil, fmt.Errorf("weekday %s: %w", key, ErrDayNotInWeek)
	}

	var meals []meal.Meal
	for _, slot := range []struct {
		kind   meal.Kind
		moment string
		dishes []dish
	}{
		{meal.Lunch, "pranzo", table.Lunch},
		{meal.Dinner, "cena", table.Dinner},
	} {
		var names []string
		for _, r := range slot.dishes {
			if name := strings.TrimSpace(r.Name); name != "" {
				names = append(names, name)
			}
		}
		nobody := slices.Contains(saved.Presences, presence{Day: key, Moment: slot.moment, People: 0})
		if len(names) == 0 || nobody {
			continue
		}
		meals = append(meals, meal.Meal{Kind: slot.kind, Dish: strings.Join(names, " + ")})
	}
	return meals, nil
}

func (s *Source) get(ctx context.Context, endpoint string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("build menu api request: %w", err)
	}
	token, err := s.tokens.Token()
	if err != nil {
		var rejected *oauth2.RetrieveError
		if errors.As(err, &rejected) {
			return nil, fmt.Errorf("fetch menu token: refused with code %q: %w",
				rejected.ErrorCode, &StatusError{Code: rejected.Response.StatusCode})
		}
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return nil, fmt.Errorf("fetch menu token: %w: %w", ErrTransport, err)
		}
		return nil, fmt.Errorf("fetch menu token: %w", err)
	}
	token.SetAuthHeader(req)
	req.Header.Set("Accept", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call menu api: %w: %w", ErrTransport, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("call menu api: %w",
			errors.Join(&StatusError{Code: resp.StatusCode}, resp.Body.Close()))
	}
	body, err := io.ReadAll(resp.Body)
	if err := errors.Join(err, resp.Body.Close()); err != nil {
		return nil, fmt.Errorf("read menu api response: %w: %w", ErrTransport, err)
	}
	return body, nil
}
