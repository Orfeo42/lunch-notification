package menuapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/orfeo42/lunch-notification/internal/meal"
)

const (
	testClientID = "client"
	testSecret   = "s3cr3t-value"
	testToken    = "access-token-value"
	tokenPath    = "/token"
	testTokenURL = "http://auth/token"
	listPath     = "/menu/settimane"
	mondayStart  = "2026-12-21"
	mondayPath   = "/menu/settimane/2026-12-21"
	saturday     = "2026-12-12"
	saturdayPath = "/menu/settimane/2026-12-12"
	overlapStart = "2026-12-23"
	overlapPath  = "/menu/settimane/2026-12-23"
)

type fakeAPI struct {
	t             *testing.T
	status        int
	bodies        map[string]string
	requests      []string
	authorization string
	accept        string
}

func (f *fakeAPI) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	f.requests = append(f.requests, r.URL.Path)
	f.authorization = r.Header.Get("Authorization")
	f.accept = r.Header.Get("Accept")
	if f.status != http.StatusOK {
		rw.WriteHeader(f.status)
		return
	}
	body, ok := f.bodies[r.URL.Path]
	if !ok {
		rw.WriteHeader(http.StatusNotFound)
		return
	}
	_, err := rw.Write([]byte(body))
	assert.NoError(f.t, err)
}

func newFakeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	return &fakeAPI{t: t, status: http.StatusOK, bodies: map[string]string{}}
}

type fakeIssuer struct {
	t        *testing.T
	status   int
	body     string
	requests int
	clientID string
	secret   string
	grant    string
}

func (f *fakeIssuer) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	f.requests++
	f.clientID, f.secret, _ = r.BasicAuth()
	f.grant = r.PostFormValue("grant_type")
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(f.status)
	_, err := rw.Write([]byte(f.body))
	assert.NoError(f.t, err)
}

func newFakeIssuer(t *testing.T) *fakeIssuer {
	t.Helper()
	body := `{"access_token":"` + testToken + `","token_type":"Bearer","expires_in":300}`
	return &fakeIssuer{t: t, status: http.StatusOK, body: body}
}

func config(baseURL, tokenURL string) Config {
	return Config{BaseURL: baseURL, TokenURL: tokenURL, ClientID: testClientID, ClientSecret: testSecret}
}

func serve(t *testing.T, handler http.Handler) string {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv.URL
}

func sourceFor(t *testing.T, baseURL, tokenURL string) *Source {
	t.Helper()
	src, err := New(context.Background(), &http.Client{}, config(baseURL, tokenURL))
	require.NoError(t, err)
	return src
}

func newSource(t *testing.T, api *fakeAPI, suffix string) *Source {
	t.Helper()
	return sourceFor(t, serve(t, api)+suffix, serve(t, newFakeIssuer(t))+tokenPath)
}

func date(t *testing.T, value string) time.Time {
	t.Helper()
	d, err := time.Parse(time.DateOnly, value)
	require.NoError(t, err)
	return d
}

func list(t *testing.T, starts ...string) string {
	t.Helper()
	weeks := make([]weekSummary, 0, len(starts))
	for _, s := range starts {
		weeks = append(weeks, weekSummary{Start: s})
	}
	body, err := json.Marshal(weeks)
	require.NoError(t, err)
	return string(body)
}

func fullWeek(t *testing.T, lunch string, presences ...presence) string {
	t.Helper()
	day := dayTable{Lunch: []dish{{Name: lunch}}, Dinner: []dish{{Name: "Rolle"}}}
	body, err := json.Marshal(week{
		Presences: presences,
		Table: map[string]dayTable{
			"lunedi": day, "martedi": day, "mercoledi": day, "giovedi": day,
			"venerdi": day, "sabato": day, "domenica": day,
		},
	})
	require.NoError(t, err)
	return string(body)
}

func meals(lunch string) []meal.Meal {
	return []meal.Meal{{Kind: meal.Lunch, Dish: lunch}, {Kind: meal.Dinner, Dish: "Rolle"}}
}

func TestNew(t *testing.T) {
	t.Run("missing url", func(t *testing.T) {
		src, err := New(context.Background(), http.DefaultClient, config("", testTokenURL))
		require.ErrorIs(t, err, ErrMissingURL)
		assert.Nil(t, src)
	})

	t.Run("url without scheme", func(t *testing.T) {
		src, err := New(context.Background(), http.DefaultClient, config("menu.example.com", testTokenURL))
		require.ErrorIs(t, err, ErrInvalidURL)
		assert.Nil(t, src)
	})

	t.Run("url with unsupported scheme", func(t *testing.T) {
		src, err := New(context.Background(), http.DefaultClient, config("ftp://menu", testTokenURL))
		require.ErrorIs(t, err, ErrInvalidURL)
		assert.Nil(t, src)
	})

	t.Run("url without host", func(t *testing.T) {
		src, err := New(context.Background(), http.DefaultClient, config("http:///menu", testTokenURL))
		require.ErrorIs(t, err, ErrInvalidURL)
		assert.Nil(t, src)
	})

	t.Run("unparseable url", func(t *testing.T) {
		src, err := New(context.Background(), http.DefaultClient, config("http://[bad", testTokenURL))
		require.ErrorIs(t, err, ErrInvalidURL)
		assert.Nil(t, src)
	})

	t.Run("missing token url", func(t *testing.T) {
		src, err := New(context.Background(), http.DefaultClient, config("http://menu", ""))
		require.ErrorIs(t, err, ErrMissingTokenURL)
		assert.Nil(t, src)
	})

	t.Run("token url without scheme", func(t *testing.T) {
		src, err := New(context.Background(), http.DefaultClient, config("http://menu", "auth.example.com/token"))
		require.ErrorIs(t, err, ErrInvalidTokenURL)
		assert.Nil(t, src)
	})

	t.Run("token url with unsupported scheme", func(t *testing.T) {
		src, err := New(context.Background(), http.DefaultClient, config("http://menu", "ftp://auth/token"))
		require.ErrorIs(t, err, ErrInvalidTokenURL)
		assert.Nil(t, src)
	})

	t.Run("token url without host", func(t *testing.T) {
		src, err := New(context.Background(), http.DefaultClient, config("http://menu", "http:///token"))
		require.ErrorIs(t, err, ErrInvalidTokenURL)
		assert.Nil(t, src)
	})

	t.Run("unparseable token url", func(t *testing.T) {
		src, err := New(context.Background(), http.DefaultClient, config("http://menu", "http://[bad"))
		require.ErrorIs(t, err, ErrInvalidTokenURL)
		assert.Nil(t, src)
	})

	t.Run("missing client id", func(t *testing.T) {
		src, err := New(context.Background(), http.DefaultClient, Config{BaseURL: "http://menu", TokenURL: testTokenURL, ClientSecret: testSecret})
		require.ErrorIs(t, err, ErrMissingCredentials)
		assert.Nil(t, src)
	})

	t.Run("missing client secret", func(t *testing.T) {
		src, err := New(context.Background(), http.DefaultClient, Config{BaseURL: "http://menu", TokenURL: testTokenURL, ClientID: testClientID})
		require.ErrorIs(t, err, ErrMissingCredentials)
		assert.Nil(t, src)
	})

	t.Run("valid config", func(t *testing.T) {
		src, err := New(context.Background(), http.DefaultClient, config("http://menu", testTokenURL))
		require.NoError(t, err)
		assert.NotNil(t, src)
	})
}

func TestDayPlan(t *testing.T) {
	t.Run("week starting monday", func(t *testing.T) {
		api := newFakeAPI(t)
		api.bodies[listPath] = list(t, mondayStart)
		api.bodies[mondayPath] = fullWeek(t, "Roastbeef")
		day := date(t, "2026-12-22")

		plan, err := newSource(t, api, "").DayPlan(context.Background(), day)
		require.NoError(t, err)
		assert.Equal(t, meal.DayPlan{Day: day, Meals: meals("Roastbeef")}, plan)
	})

	t.Run("week starting saturday asked for wednesday", func(t *testing.T) {
		api := newFakeAPI(t)
		api.bodies[listPath] = list(t, saturday)
		api.bodies[saturdayPath] = `{"tabella":{"mercoledi":{"pranzo":[{"nome":"Zuppa"}],"cena":[]}}}`

		plan, err := newSource(t, api, "").DayPlan(context.Background(), date(t, "2026-12-16"))
		require.NoError(t, err)
		assert.Equal(t, []meal.Meal{{Kind: meal.Lunch, Dish: "Zuppa"}}, plan.Meals)
	})

	t.Run("first day of week included", func(t *testing.T) {
		api := newFakeAPI(t)
		api.bodies[listPath] = list(t, saturday)
		api.bodies[saturdayPath] = fullWeek(t, "Zuppa")

		plan, err := newSource(t, api, "").DayPlan(context.Background(), date(t, saturday))
		require.NoError(t, err)
		assert.Equal(t, meals("Zuppa"), plan.Meals)
	})

	t.Run("last day of week included", func(t *testing.T) {
		api := newFakeAPI(t)
		api.bodies[listPath] = list(t, saturday)
		api.bodies[saturdayPath] = fullWeek(t, "Zuppa")

		plan, err := newSource(t, api, "").DayPlan(context.Background(), date(t, "2026-12-18"))
		require.NoError(t, err)
		assert.Equal(t, meals("Zuppa"), plan.Meals)
	})

	t.Run("day after last day excluded", func(t *testing.T) {
		api := newFakeAPI(t)
		api.bodies[listPath] = list(t, saturday)

		plan, err := newSource(t, api, "").DayPlan(context.Background(), date(t, "2026-12-19"))
		require.NoError(t, err)
		assert.Empty(t, plan.Meals)
		assert.Equal(t, []string{listPath}, api.requests)
	})

	t.Run("gap gives no meals and no detail request", func(t *testing.T) {
		api := newFakeAPI(t)
		api.bodies[listPath] = list(t, mondayStart, saturday)
		day := date(t, "2026-12-20")

		plan, err := newSource(t, api, "").DayPlan(context.Background(), day)
		require.NoError(t, err)
		assert.Equal(t, meal.DayPlan{Day: day}, plan)
		assert.Equal(t, []string{listPath}, api.requests)
	})

	t.Run("overlap picks latest start listed last", func(t *testing.T) {
		api := newFakeAPI(t)
		api.bodies[listPath] = list(t, mondayStart, overlapStart)
		api.bodies[overlapPath] = fullWeek(t, "Latest")

		plan, err := newSource(t, api, "").DayPlan(context.Background(), date(t, "2026-12-24"))
		require.NoError(t, err)
		assert.Equal(t, meals("Latest"), plan.Meals)
	})

	t.Run("overlap picks latest start listed first", func(t *testing.T) {
		api := newFakeAPI(t)
		api.bodies[listPath] = list(t, overlapStart, mondayStart)
		api.bodies[overlapPath] = fullWeek(t, "Latest")

		plan, err := newSource(t, api, "").DayPlan(context.Background(), date(t, "2026-12-24"))
		require.NoError(t, err)
		assert.Equal(t, meals("Latest"), plan.Meals)
	})

	t.Run("main and side joined and blanks dropped", func(t *testing.T) {
		api := newFakeAPI(t)
		api.bodies[listPath] = list(t, mondayStart)
		api.bodies[mondayPath] = `{"tabella":{"lunedi":{"pranzo":[{"nome":" Roastbeef "},{"nome":"  "},{"nome":"Manca contorno"}],"cena":[]}}}`

		plan, err := newSource(t, api, "").DayPlan(context.Background(), date(t, mondayStart))
		require.NoError(t, err)
		assert.Equal(t, []meal.Meal{{Kind: meal.Lunch, Dish: "Roastbeef + Manca contorno"}}, plan.Meals)
	})

	t.Run("empty slot skipped", func(t *testing.T) {
		api := newFakeAPI(t)
		api.bodies[listPath] = list(t, mondayStart)
		api.bodies[mondayPath] = `{"tabella":{"lunedi":{"pranzo":[],"cena":[{"nome":"Rolle"}]}}}`

		plan, err := newSource(t, api, "").DayPlan(context.Background(), date(t, mondayStart))
		require.NoError(t, err)
		assert.Equal(t, []meal.Meal{{Kind: meal.Dinner, Dish: "Rolle"}}, plan.Meals)
	})

	t.Run("nobody present skips meal and one person keeps it", func(t *testing.T) {
		api := newFakeAPI(t)
		api.bodies[listPath] = list(t, mondayStart)
		api.bodies[mondayPath] = fullWeek(t, "Roastbeef",
			presence{Day: "lunedi", Moment: "pranzo", People: 0},
			presence{Day: "lunedi", Moment: "cena", People: 1},
		)

		plan, err := newSource(t, api, "").DayPlan(context.Background(), date(t, mondayStart))
		require.NoError(t, err)
		assert.Equal(t, []meal.Meal{{Kind: meal.Dinner, Dish: "Rolle"}}, plan.Meals)
	})

	t.Run("rome midnight keeps calendar day", func(t *testing.T) {
		rome, err := time.LoadLocation("Europe/Rome")
		require.NoError(t, err)
		api := newFakeAPI(t)
		api.bodies[listPath] = list(t, mondayStart)
		api.bodies[mondayPath] = fullWeek(t, "Roastbeef")
		day := time.Date(2026, 12, 21, 0, 0, 0, 0, rome)

		plan, err := newSource(t, api, "").DayPlan(context.Background(), day)
		require.NoError(t, err)
		assert.Equal(t, meal.DayPlan{Day: day, Meals: meals("Roastbeef")}, plan)
	})

	t.Run("sends bearer token and paths", func(t *testing.T) {
		api := newFakeAPI(t)
		api.bodies[listPath] = list(t, mondayStart)
		api.bodies[mondayPath] = fullWeek(t, "Roastbeef")

		_, err := newSource(t, api, "").DayPlan(context.Background(), date(t, mondayStart))
		require.NoError(t, err)
		assert.Equal(t, []string{listPath, mondayPath}, api.requests)
		assert.Equal(t, "Bearer "+testToken, api.authorization)
		assert.Equal(t, "application/json", api.accept)
	})

	t.Run("base url with trailing slash", func(t *testing.T) {
		api := newFakeAPI(t)
		api.bodies[listPath] = list(t, mondayStart)
		api.bodies[mondayPath] = fullWeek(t, "Roastbeef")

		_, err := newSource(t, api, "/").DayPlan(context.Background(), date(t, mondayStart))
		require.NoError(t, err)
		assert.Equal(t, []string{listPath, mondayPath}, api.requests)
	})

	t.Run("unauthorized returns status error", func(t *testing.T) {
		api := newFakeAPI(t)
		api.status = http.StatusUnauthorized

		_, err := newSource(t, api, "").DayPlan(context.Background(), date(t, mondayStart))
		var statusErr *StatusError
		require.ErrorAs(t, err, &statusErr)
		assert.Equal(t, http.StatusUnauthorized, statusErr.Code)
	})

	t.Run("unavailable on detail returns status error", func(t *testing.T) {
		api := newFakeAPI(t)
		api.bodies[listPath] = list(t, mondayStart)
		srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			if r.URL.Path != listPath {
				rw.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			api.ServeHTTP(rw, r)
		}))
		t.Cleanup(srv.Close)
		src := sourceFor(t, srv.URL, serve(t, newFakeIssuer(t))+tokenPath)

		_, err := src.DayPlan(context.Background(), date(t, mondayStart))
		var statusErr *StatusError
		require.ErrorAs(t, err, &statusErr)
		assert.Equal(t, http.StatusServiceUnavailable, statusErr.Code)
		assert.NotErrorIs(t, err, ErrTransport)
	})

	t.Run("unreachable server returns url error", func(t *testing.T) {
		srv := httptest.NewServer(newFakeAPI(t))
		srv.Close()
		src := sourceFor(t, srv.URL, serve(t, newFakeIssuer(t))+tokenPath)

		_, err := src.DayPlan(context.Background(), date(t, mondayStart))
		var urlErr *url.Error
		require.ErrorAs(t, err, &urlErr)
		require.ErrorIs(t, err, ErrTransport)
	})

	t.Run("truncated body returns transport error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
			rw.Header().Set("Content-Length", "64")
			_, err := rw.Write([]byte("["))
			assert.NoError(t, err)
		}))
		t.Cleanup(srv.Close)
		src := sourceFor(t, srv.URL, serve(t, newFakeIssuer(t))+tokenPath)

		_, err := src.DayPlan(context.Background(), date(t, mondayStart))
		require.ErrorIs(t, err, ErrTransport)
		require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	})

	t.Run("invalid week list json returns error", func(t *testing.T) {
		api := newFakeAPI(t)
		api.bodies[listPath] = "{"

		_, err := newSource(t, api, "").DayPlan(context.Background(), date(t, mondayStart))
		var syntaxErr *json.SyntaxError
		require.ErrorAs(t, err, &syntaxErr)
	})

	t.Run("invalid week json returns error", func(t *testing.T) {
		api := newFakeAPI(t)
		api.bodies[listPath] = list(t, mondayStart)
		api.bodies[mondayPath] = "{"

		_, err := newSource(t, api, "").DayPlan(context.Background(), date(t, mondayStart))
		var syntaxErr *json.SyntaxError
		require.ErrorAs(t, err, &syntaxErr)
	})

	t.Run("invalid week start returns error", func(t *testing.T) {
		api := newFakeAPI(t)
		api.bodies[listPath] = list(t, "soon")

		_, err := newSource(t, api, "").DayPlan(context.Background(), date(t, mondayStart))
		var parseErr *time.ParseError
		require.ErrorAs(t, err, &parseErr)
	})

	t.Run("missing weekday returns error", func(t *testing.T) {
		api := newFakeAPI(t)
		api.bodies[listPath] = list(t, mondayStart)
		api.bodies[mondayPath] = `{"tabella":{}}`

		_, err := newSource(t, api, "").DayPlan(context.Background(), date(t, mondayStart))
		require.ErrorIs(t, err, ErrDayNotInWeek)
	})
}

func TestDayPlanToken(t *testing.T) {
	t.Run("requested once and reused across calls", func(t *testing.T) {
		api := newFakeAPI(t)
		api.bodies[listPath] = list(t, mondayStart)
		api.bodies[mondayPath] = fullWeek(t, "Roastbeef")
		issuer := newFakeIssuer(t)
		src := sourceFor(t, serve(t, api), serve(t, issuer)+tokenPath)

		_, err := src.DayPlan(context.Background(), date(t, mondayStart))
		require.NoError(t, err)
		_, err = src.DayPlan(context.Background(), date(t, mondayStart))
		require.NoError(t, err)

		assert.Len(t, api.requests, 4)
		assert.Equal(t, 1, issuer.requests)
		assert.Equal(t, testClientID, issuer.clientID)
		assert.Equal(t, testSecret, issuer.secret)
		assert.Equal(t, "client_credentials", issuer.grant)
	})

	t.Run("rejected client returns status error without response body", func(t *testing.T) {
		api := newFakeAPI(t)
		issuer := newFakeIssuer(t)
		issuer.status = http.StatusUnauthorized
		issuer.body = `{"error":"invalid_client","error_description":"` + testSecret + `"}`

		_, err := sourceFor(t, serve(t, api), serve(t, issuer)+tokenPath).
			DayPlan(context.Background(), date(t, mondayStart))
		var statusErr *StatusError
		require.ErrorAs(t, err, &statusErr)
		assert.Equal(t, http.StatusUnauthorized, statusErr.Code)
		require.NotErrorIs(t, err, ErrTransport)
		require.ErrorContains(t, err, `fetch menu token: refused with code "invalid_client"`)
		assert.NotContains(t, err.Error(), testSecret)
		assert.Empty(t, api.requests)
		assert.Equal(t, 1, issuer.requests)
	})

	t.Run("unreachable endpoint returns transport error", func(t *testing.T) {
		api := newFakeAPI(t)
		srv := httptest.NewServer(newFakeIssuer(t))
		srv.Close()

		_, err := sourceFor(t, serve(t, api), srv.URL+tokenPath).DayPlan(context.Background(), date(t, mondayStart))
		require.ErrorIs(t, err, ErrTransport)
		var urlErr *url.Error
		require.ErrorAs(t, err, &urlErr)
		assert.NotContains(t, err.Error(), testSecret)
		assert.Empty(t, api.requests)
	})

	t.Run("answer without access token returns error", func(t *testing.T) {
		api := newFakeAPI(t)
		issuer := newFakeIssuer(t)
		issuer.body = "{}"

		_, err := sourceFor(t, serve(t, api), serve(t, issuer)+tokenPath).
			DayPlan(context.Background(), date(t, mondayStart))
		require.Error(t, err)
		require.NotErrorIs(t, err, ErrTransport)
		assert.Empty(t, api.requests)
	})

	t.Run("token request uses the given client", func(t *testing.T) {
		release := make(chan struct{})
		tokenURL := serve(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
		t.Cleanup(func() { close(release) })
		src, err := New(context.Background(), &http.Client{Timeout: time.Millisecond}, config("http://menu", tokenURL))
		require.NoError(t, err)

		_, err = src.DayPlan(context.Background(), date(t, mondayStart))
		require.ErrorIs(t, err, ErrTransport)
		require.ErrorIs(t, err, context.DeadlineExceeded)
	})

	t.Run("redirect to login page returns error", func(t *testing.T) {
		menuURL := serve(t, http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/login" {
				http.Redirect(rw, r, "/login", http.StatusFound)
				return
			}
			_, err := rw.Write([]byte("<!DOCTYPE html><title>Sign in</title>"))
			assert.NoError(t, err)
		}))

		plan, err := sourceFor(t, menuURL, serve(t, newFakeIssuer(t))+tokenPath).
			DayPlan(context.Background(), date(t, mondayStart))
		var syntaxErr *json.SyntaxError
		require.ErrorAs(t, err, &syntaxErr)
		assert.Empty(t, plan.Meals)
	})
}
