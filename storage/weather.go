package storage

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	WeatherClear        = "clear"
	WeatherPartlyCloudy = "partly"
	WeatherCloudy       = "cloudy"
	WeatherFog          = "fog"
	WeatherRain         = "rain"
	WeatherSnow         = "snow"
	WeatherHail         = "hail"
	WeatherStorm        = "storm"
)

type WeatherSnapshot struct {
	Ready      bool
	City       string
	TempC      float64
	CloudCover int
	WindKmh    float64
	Intensity  float32 // 0.0 .. 1.0
	HasHail    bool
	Code       int
	Kind       string
	Desc       string
	IsDay      bool
	UpdatedAt  time.Time
}

func formatTempC(t float64) string {
	v := int(math.Round(t))
	if v > 0 {
		return fmt.Sprintf("+%d°", v)
	}
	return fmt.Sprintf("%d°", v)
}

func (w WeatherSnapshot) FormatShort() string {
	if !w.Ready {
		return ""
	}
	return fmt.Sprintf("%s • %s", formatTempC(w.TempC), w.Desc)
}

type WeatherService struct {
	mu           sync.RWMutex
	snap         WeatherSnapshot
	fetching     bool
	lastQuery    string
	cachedLat    float64
	cachedLon    float64
	cachedCity   string
	hasGeoCache  bool
	lastErrorMsg string
}

func NewWeatherService() *WeatherService {
	return &WeatherService{}
}

func (s *WeatherService) Current() WeatherSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snap
}

func (s *WeatherService) LastError() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastErrorMsg
}

func (s *WeatherService) RefreshAsync(city string, force bool) {
	cleanCity := strings.TrimSpace(city)

	s.mu.Lock()
	if s.fetching {
		s.mu.Unlock()
		return
	}
	sameCity := strings.EqualFold(s.lastQuery, cleanCity)
	if !force && sameCity && s.snap.Ready && time.Since(s.snap.UpdatedAt) < 30*time.Minute {
		s.mu.Unlock()
		return
	}
	s.fetching = true
	useGeoCache := sameCity && s.hasGeoCache
	lat, lon, resolvedCity := s.cachedLat, s.cachedLon, s.cachedCity
	s.mu.Unlock()

	go func() {
		client := &http.Client{Timeout: 6 * time.Second}
		var err error

		if !useGeoCache {
			if cleanCity != "" {
				lat, lon, resolvedCity, err = geocodeCityOpenMeteo(client, cleanCity)
			} else {
				lat, lon, resolvedCity, err = detectLocationByIP(client)
			}
			if err != nil {
				s.mu.Lock()
				s.fetching = false
				s.lastErrorMsg = err.Error()
				s.mu.Unlock()
				return
			}
		}

		snap, err := fetchOpenMeteoCurrent(client, lat, lon, resolvedCity)
		s.mu.Lock()
		s.fetching = false
		if err != nil {
			s.lastErrorMsg = err.Error()
		} else {
			s.snap = snap
			s.lastQuery = cleanCity
			s.cachedLat = lat
			s.cachedLon = lon
			s.cachedCity = resolvedCity
			s.hasGeoCache = true
			s.lastErrorMsg = ""
		}
		s.mu.Unlock()
	}()
}

func geocodeCityOpenMeteo(client *http.Client, city string) (lat, lon float64, name string, err error) {
	u := "https://geocoding-api.open-meteo.com/v1/search?count=1&language=ru&format=json&name=" + url.QueryEscape(city)
	resp, err := client.Get(u)
	if err != nil {
		return 0, 0, "", err
	}
	defer resp.Body.Close()

	var parsed struct {
		Results []struct {
			Name      string  `json:"name"`
			Latitude  float64 `json:"latitude"`
			Longitude float64 `json:"longitude"`
		} `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return 0, 0, "", err
	}
	if len(parsed.Results) == 0 {
		return 0, 0, "", fmt.Errorf("город не найден")
	}
	r := parsed.Results[0]
	return r.Latitude, r.Longitude, r.Name, nil
}

func detectLocationByIP(client *http.Client) (lat, lon float64, city string, err error) {
	if resp, e := client.Get("https://ipwho.is/"); e == nil {
		var p struct {
			Success   bool    `json:"success"`
			City      string  `json:"city"`
			Latitude  float64 `json:"latitude"`
			Longitude float64 `json:"longitude"`
		}
		if resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&p) == nil && p.Success {
			_ = resp.Body.Close()
			return p.Latitude, p.Longitude, p.City, nil
		}
		_ = resp.Body.Close()
	}

	resp, err := client.Get("http://ip-api.com/json/?fields=status,lat,lon,city&lang=ru")
	if err != nil {
		return 0, 0, "", err
	}
	defer resp.Body.Close()

	var p2 struct {
		Status string  `json:"status"`
		City   string  `json:"city"`
		Lat    float64 `json:"lat"`
		Lon    float64 `json:"lon"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&p2); err != nil || p2.Status != "success" {
		return 0, 0, "", fmt.Errorf("не удалось определить регион")
	}
	return p2.Lat, p2.Lon, p2.City, nil
}

func fetchOpenMeteoCurrent(client *http.Client, lat, lon float64, city string) (WeatherSnapshot, error) {
	u := fmt.Sprintf(
		"https://api.open-meteo.com/v1/forecast?latitude=%.4f&longitude=%.4f&current=temperature_2m,weather_code,cloud_cover,is_day,wind_speed_10m,precipitation&timezone=auto",
		lat, lon,
	)
	resp, err := client.Get(u)
	if err != nil {
		return WeatherSnapshot{}, err
	}
	defer resp.Body.Close()

	var parsed struct {
		Current struct {
			TempC         float64 `json:"temperature_2m"`
			Code          int     `json:"weather_code"`
			CloudCover    int     `json:"cloud_cover"`
			IsDay         int     `json:"is_day"`
			WindKmh       float64 `json:"wind_speed_10m"`
			Precipitation float64 `json:"precipitation"`
		} `json:"current"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return WeatherSnapshot{}, err
	}

	kind, desc, intensity, hasHail := mapWMOWeather(parsed.Current.Code, parsed.Current.CloudCover, parsed.Current.Precipitation)
	return WeatherSnapshot{
		Ready:      true,
		City:       city,
		TempC:      parsed.Current.TempC,
		CloudCover: parsed.Current.CloudCover,
		WindKmh:    parsed.Current.WindKmh,
		Intensity:  intensity,
		HasHail:    hasHail,
		Code:       parsed.Current.Code,
		Kind:       kind,
		Desc:       desc,
		IsDay:      parsed.Current.IsDay == 1,
		UpdatedAt:  time.Now(),
	}, nil
}

func mapWMOWeather(code, clouds int, precip float64) (kind, desc string, intensity float32, hasHail bool) {
	switch code {
	case 0:
		return WeatherClear, "Ясно", 0.0, false
	case 1:
		return WeatherPartlyCloudy, "Малообл.", 0.25, false
	case 2:
		return WeatherPartlyCloudy, "Облачно", 0.55, false
	case 3:
		return WeatherCloudy, "Пасмурно", 0.85, false
	case 45, 48:
		return WeatherFog, "Туман", 0.85, false
	case 51:
		return WeatherRain, "Морось", 0.28, false
	case 53, 55, 56, 57:
		return WeatherRain, "Морось", 0.45, false
	case 61, 80:
		return WeatherRain, "Дождь", 0.48, false
	case 63, 81:
		return WeatherRain, "Дождь", 0.72, false
	case 65, 82:
		return WeatherRain, "Ливень", 1.0, false
	case 66, 67:
		return WeatherHail, "Лед. дождь", 0.72, true
	case 71, 85:
		return WeatherSnow, "Снег", 0.45, false
	case 73:
		return WeatherSnow, "Снег", 0.72, false
	case 75, 86:
		return WeatherSnow, "Снегопад", 1.0, false
	case 77:
		return WeatherHail, "Град", 0.65, true
	case 95:
		return WeatherStorm, "Гроза", 0.85, false
	case 96, 99:
		return WeatherStorm, "Гроза, град", 1.0, true
	default:
		if precip > 2.0 {
			return WeatherRain, "Дождь", 0.8, false
		}
		if clouds >= 70 {
			return WeatherCloudy, "Пасмурно", 0.8, false
		}
		if clouds >= 30 {
			return WeatherPartlyCloudy, "Облачно", 0.5, false
		}
		return WeatherClear, "Ясно", 0.0, false
	}
}
