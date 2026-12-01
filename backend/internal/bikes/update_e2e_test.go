package bikes_test

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/DerDaehne/wff/internal/fitparse/fitfixture"
	"github.com/muktihari/fit/profile/typedef"
)

func TestBikeUpdateChangesOnlyWhatIsSentAndExplainsRefusals(t *testing.T) {
	srv := startTestServer(t)
	stamp := time.Now().UnixNano()
	rider := srv.registerRider(t, fmt.Sprintf("bike-update-%d", stamp), "Bike Update")
	other := srv.registerRider(t, fmt.Sprintf("bike-update-other-%d", stamp), "Other Rider")
	gravel := createBike(t, rider, srv.url, "Gravelbike")
	road := createBike(t, rider, srv.url, "Rennrad")

	t.Run("a new name keeps the chain interval", func(t *testing.T) {
		got := findBike(t, patchBike(t, rider, srv.url, road.ID, map[string]any{"name": "Zeitfahrrad"}), road.ID)
		if got.Name != "Zeitfahrrad" || got.ChainIntervalKm != 3000 {
			t.Errorf("bike after rename = %+v, want name Zeitfahrrad with interval 3000", got)
		}
	})
	t.Run("a new chain interval keeps the name", func(t *testing.T) {
		got := findBike(t, patchBike(t, rider, srv.url, road.ID, map[string]any{"chain_interval_km": 2500}), road.ID)
		if got.Name != "Zeitfahrrad" || got.ChainIntervalKm != 2500 || got.ChainDueKm != 2500 {
			t.Errorf("bike after interval change = %+v, want Zeitfahrrad with interval and due 2500", got)
		}
	})
	t.Run("retiring a bike that is not active leaves the active one", func(t *testing.T) {
		list := patchBike(t, rider, srv.url, road.ID, map[string]any{"retired": true})
		if findBike(t, list, road.ID).RetiredAt == nil || !findBike(t, list, gravel.ID).Active {
			t.Errorf("after retiring the inactive bike = %+v, want it retired and the other still active", list)
		}
	})
	t.Run("unretiring clears the retirement", func(t *testing.T) {
		got := findBike(t, patchBike(t, rider, srv.url, road.ID, map[string]any{"retired": false}), road.ID)
		if got.RetiredAt != nil || got.Active {
			t.Errorf("bike after unretiring = %+v, want no retired_at and still inactive", got)
		}
	})
	t.Run("refusals carry their reason", func(t *testing.T) {
		assertPatchRefused(t, rider, fmt.Sprintf("%s/api/bikes/%d", srv.url, road.ID), `{"chain_interval_km":0}`,
			http.StatusBadRequest, "chain_interval_km must be positive\n")
		assertPatchRefused(t, rider, fmt.Sprintf("%s/api/bikes/%d", srv.url, road.ID), `{"name":`,
			http.StatusBadRequest, "invalid request\n")
		assertPatchRefused(t, other, fmt.Sprintf("%s/api/bikes/%d", srv.url, road.ID), `{"name":"Meins"}`,
			http.StatusNotFound, "bike not found\n")
		assertPatchRefused(t, rider, srv.url+"/api/bikes/abc", `{"name":"Meins"}`, http.StatusNotFound, "bike not found\n")
	})
}

func TestTrainerHoursDoNotSlowABikesAverageSpeed(t *testing.T) {
	srv := startTestServer(t)
	rider := srv.registerRider(t, fmt.Sprintf("bike-trainer-%d", time.Now().UnixNano()), "Bike Trainer")
	gravel := createBike(t, rider, srv.url, "Gravelbike")
	outdoor := fitfixture.ValidActivity(343434, time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC), 10)
	trainer := fitfixture.HeartRateOnlyActivity(353535, time.Date(2026, 7, 21, 18, 0, 0, 0, time.UTC), 600, typedef.SubSportIndoorCycling, false)
	for _, fit := range [][]byte{outdoor, trainer} {
		if _, status := doUploadMultipart(t, rider, srv.url, fit); status != http.StatusCreated {
			t.Fatalf("upload: status = %d", status)
		}
	}

	got := findBike(t, listBikes(t, rider, srv.url), gravel.ID)
	want := bike{ID: gravel.ID, Name: "Gravelbike", Active: true, DistanceKm: 0.05, ChainIntervalKm: 3000,
		ChainDueKm: 2999.95, RideCount: 2, MovingSeconds: 610, ElevationGainMeters: 42, AvgSpeedKmh: 18}
	if got != want {
		t.Errorf("bike = %+v,\nwant %+v (speed over the 10 outdoor seconds only)", got, want)
	}
}

func assertPatchRefused(t *testing.T, client *http.Client, url, body string, wantStatus int, wantText string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPatch, url, bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("build PATCH request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("PATCH %s: %v", url, err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus || string(respBody) != wantText {
		t.Errorf("PATCH %s %s = %d %q, want %d %q", url, body, resp.StatusCode, respBody, wantStatus, wantText)
	}
}

func TestBikeRenameRefusesAnEmptyNameAsCreationDoes(t *testing.T) {
	srv := startTestServer(t)
	rider := srv.registerRider(t, fmt.Sprintf("bike-rename-%d", time.Now().UnixNano()), "Bike Rename")
	road := createBike(t, rider, srv.url, "Rennrad")
	url := fmt.Sprintf("%s/api/bikes/%d", srv.url, road.ID)

	for _, body := range []string{`{"name":""}`, `{"name":"   "}`, `{"name":"","retired":true}`} {
		assertPatchRefused(t, rider, url, body, http.StatusBadRequest, "name is required\n")
	}
	got := findBike(t, listBikes(t, rider, srv.url), road.ID)
	if got.Name != "Rennrad" || got.RetiredAt != nil {
		t.Errorf("bike after refused renames = %+v, want it named Rennrad and not retired", got)
	}
}
