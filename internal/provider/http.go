package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"weather-service-be/internal/domain"
)

// HTTPSource identifies readings fetched from the Open-Meteo HTTP adapter.
const HTTPSource = "open-meteo"

// HTTPProvider fetches current and hourly forecasts from an Open-Meteo compatible endpoint.
// Wrap it with ResilientProvider for per-attempt timeouts, retries, and staleness checks.
type HTTPProvider struct {
	baseURL string
	apiKey  string
	client  *http.Client
	now     func() time.Time
}

var _ WeatherProvider = (*HTTPProvider)(nil)

// NewHTTPProvider constructs an HTTPProvider targeting baseURL (e.g. https://api.open-meteo.com).
func NewHTTPProvider(baseURL, apiKey string, client *http.Client) (*HTTPProvider, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" {
		return nil, fmt.Errorf("%w: weather provider base URL must not be empty", domain.ErrInvalidInput)
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("%w: invalid weather provider base URL %q", domain.ErrInvalidInput, baseURL)
	}
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	return &HTTPProvider{
		baseURL: trimmed,
		apiKey:  strings.TrimSpace(apiKey),
		client:  client,
		now:     time.Now,
	}, nil
}

type openMeteoResponse struct {
	Current struct {
		Time               string   `json:"time"`
		Temperature2m      *float64 `json:"temperature_2m"`
		RelativeHumidity2m *float64 `json:"relative_humidity_2m"`
		WeatherCode        *int     `json:"weather_code"`
		IsDay              *int     `json:"is_day"`
		WindSpeed10m       *float64 `json:"wind_speed_10m"`
		UVIndex            *float64 `json:"uv_index"`
		Precipitation      *float64 `json:"precipitation"`
	} `json:"current"`
	Hourly struct {
		Time               []string   `json:"time"`
		Temperature2m      []*float64 `json:"temperature_2m"`
		RelativeHumidity2m []*float64 `json:"relative_humidity_2m"`
		WeatherCode        []*int     `json:"weather_code"`
		IsDay              []*int     `json:"is_day"`
		WindSpeed10m       []*float64 `json:"wind_speed_10m"`
		UVIndex            []*float64 `json:"uv_index"`
		Precipitation      []*float64 `json:"precipitation"`
	} `json:"hourly"`
}

func intToBoolPtr(v *int) *bool {
	if v == nil {
		return nil
	}
	b := *v != 0
	return &b
}

// FetchForecast requests current and 24-hour forecast data for lat/lon.
// HTTP 429 and 5xx responses are wrapped with NewRetryableError.
func (p *HTTPProvider) FetchForecast(ctx context.Context, lat, lon float64) (Forecast, error) {
	endpoint, err := url.Parse(p.baseURL + "/v1/forecast")
	if err != nil {
		return Forecast{}, fmt.Errorf("build forecast url: %w", err)
	}
	q := endpoint.Query()
	q.Set("latitude", strconv.FormatFloat(lat, 'f', 4, 64))
	q.Set("longitude", strconv.FormatFloat(lon, 'f', 4, 64))
	q.Set("current", "temperature_2m,relative_humidity_2m,weather_code,is_day,wind_speed_10m,uv_index,precipitation")
	q.Set("hourly", "temperature_2m,relative_humidity_2m,weather_code,is_day,wind_speed_10m,uv_index,precipitation")
	q.Set("timezone", "UTC")
	q.Set("forecast_days", "1")
	if p.apiKey != "" {
		q.Set("apikey", p.apiKey)
	}
	endpoint.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return Forecast{}, fmt.Errorf("build forecast request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return Forecast{}, fmt.Errorf("fetch forecast: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		statusErr := fmt.Errorf("weather provider returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= http.StatusInternalServerError {
			return Forecast{}, NewRetryableError(statusErr)
		}
		return Forecast{}, statusErr
	}

	var payload openMeteoResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&payload); err != nil {
		return Forecast{}, fmt.Errorf("decode forecast json: %w", err)
	}

	fetchedAt := p.now().UTC()
	n := len(payload.Hourly.Time)
	hourly := make([]domain.ForecastPoint, 0, n)
	for i := 0; i < n; i++ {
		ts, err := parseOpenMeteoTime(payload.Hourly.Time[i])
		if err != nil {
			return Forecast{}, fmt.Errorf("parse hourly timestamp[%d]: %w", i, err)
		}
		var temp, hum, wind, uv, precip *float64
		var code *int
		var isDay *bool
		if i < len(payload.Hourly.Temperature2m) {
			temp = payload.Hourly.Temperature2m[i]
		}
		if i < len(payload.Hourly.RelativeHumidity2m) {
			hum = payload.Hourly.RelativeHumidity2m[i]
		}
		if i < len(payload.Hourly.WeatherCode) {
			code = payload.Hourly.WeatherCode[i]
		}
		if i < len(payload.Hourly.IsDay) {
			isDay = intToBoolPtr(payload.Hourly.IsDay[i])
		}
		if i < len(payload.Hourly.WindSpeed10m) {
			wind = payload.Hourly.WindSpeed10m[i]
		}
		if i < len(payload.Hourly.UVIndex) {
			uv = payload.Hourly.UVIndex[i]
		}
		if i < len(payload.Hourly.Precipitation) {
			precip = payload.Hourly.Precipitation[i]
		}
		hourly = append(hourly, domain.ForecastPoint{
			Hour:            ts,
			TempC:           temp,
			HumidityPct:     hum,
			WeatherCode:     code,
			IsDay:           isDay,
			WindSpeedKmh:    wind,
			UVIndex:         uv,
			PrecipitationMM: precip,
			Source:          HTTPSource,
			FetchedAt:       fetchedAt,
		})
	}

	var current domain.ForecastPoint
	if payload.Current.Time != "" {
		ts, err := parseOpenMeteoTime(payload.Current.Time)
		if err != nil {
			return Forecast{}, fmt.Errorf("parse current timestamp: %w", err)
		}
		current = domain.ForecastPoint{
			Hour:            ts,
			TempC:           payload.Current.Temperature2m,
			HumidityPct:     payload.Current.RelativeHumidity2m,
			WeatherCode:     payload.Current.WeatherCode,
			IsDay:           intToBoolPtr(payload.Current.IsDay),
			WindSpeedKmh:    payload.Current.WindSpeed10m,
			UVIndex:         payload.Current.UVIndex,
			PrecipitationMM: payload.Current.Precipitation,
			Source:          HTTPSource,
			FetchedAt:       fetchedAt,
		}
	} else if len(hourly) > 0 {
		current = hourly[0]
	}

	return Forecast{
		Source:    HTTPSource,
		FetchedAt: fetchedAt,
		Current:   current,
		Hourly:    hourly,
	}, nil
}

func parseOpenMeteoTime(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	t, err := time.Parse("2006-01-02T15:04", s)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid timestamp %q: %w", s, err)
	}
	return t.UTC(), nil
}
