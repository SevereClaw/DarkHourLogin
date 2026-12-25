package main

// Weather for the lock screen from open-meteo.com (free, no key). Nothing is
// requested until the user enters a city.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type weatherReport struct {
	Temp float64
	Code int
}

func (w weatherReport) String() string {
	t := int(math.Round(w.Temp))
	return fmt.Sprintf("%s   %+d°", weatherName(w.Code), t)
}

func weatherName(code int) string {
	switch {
	case code == 0:
		return "CLEAR"
	case code <= 2:
		return "PARTLY CLOUDY"
	case code == 3:
		return "OVERCAST"
	case code <= 48:
		return "FOG"
	case code <= 57:
		return "DRIZZLE"
	case code <= 67:
		return "RAIN"
	case code <= 77:
		return "SNOW"
	case code <= 82:
		return "SHOWERS"
	case code <= 86:
		return "SNOW"
	default:
		return "THUNDERSTORM"
	}
}

type weatherClient struct {
	geoURL, wxURL string
	http          *http.Client

	mu      sync.Mutex
	city    string
	next    time.Time
	busy    bool
	report  *weatherReport
	failure string
}

var weather = &weatherClient{
	geoURL: "https://geocoding-api.open-meteo.com/v1/search",
	wxURL:  "https://api.open-meteo.com/v1/forecast",
	http:   &http.Client{Timeout: 15 * time.Second},
}

// get returns the latest report, refreshing it in the background. A new city
// waits a moment, so typing its name does not send every letter.
func (w *weatherClient) get(city string, now time.Time) (*weatherReport, string) {
	city = strings.TrimSpace(city)
	w.mu.Lock()
	defer w.mu.Unlock()
	if city != w.city {
		w.city, w.next, w.report, w.failure = city, now.Add(1500*time.Millisecond), nil, ""
	}
	if city != "" && !w.busy && !now.Before(w.next) {
		w.busy = true
		go w.refresh(city)
	}
	return w.report, w.failure
}

func (w *weatherClient) refresh(city string) {
	r, err := w.fetch(city)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.busy = false
	if city != w.city {
		return
	}
	if err != nil {
		w.failure, w.next = err.Error(), time.Now().Add(5*time.Minute)
		return
	}
	w.report, w.failure, w.next = &r, "", time.Now().Add(30*time.Minute)
}

var errNoCity = errors.New("Город не найден")

func (w *weatherClient) fetch(city string) (r weatherReport, err error) {
	var geo struct {
		Results []struct{ Latitude, Longitude float64 }
	}
	if err = w.load(w.geoURL, url.Values{"name": {city}, "count": {"1"}, "language": {"ru"}}, &geo); err != nil {
		return
	}
	if len(geo.Results) == 0 {
		return r, errNoCity
	}
	var wx struct {
		Current *struct {
			Temp float64 `json:"temperature_2m"`
			Code int     `json:"weather_code"`
		}
	}
	at := geo.Results[0]
	if err = w.load(w.wxURL, url.Values{"latitude": {fmt.Sprintf("%.2f", at.Latitude)}, "longitude": {fmt.Sprintf("%.2f", at.Longitude)},
		"current": {"temperature_2m,weather_code"}}, &wx); err != nil {
		return
	}
	if wx.Current == nil {
		return r, errors.New("Погода недоступна")
	}
	return weatherReport{wx.Current.Temp, wx.Current.Code}, nil
}

func (w *weatherClient) load(base string, q url.Values, v any) error {
	resp, err := w.http.Get(base + "?" + q.Encode())
	if err != nil {
		return errors.New("Погода недоступна: нет связи")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v) != nil {
		return errors.New("Погода недоступна")
	}
	return nil
}
