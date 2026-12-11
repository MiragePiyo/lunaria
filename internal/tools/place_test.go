package tools

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestPlaceTableCoversPrefectures(t *testing.T) {
	if len(places) != 47 {
		t.Fatalf("prefectures %d", len(places))
	}
	offices := map[string]string{}
	for _, p := range places {
		if len(p.Office) != 6 {
			t.Fatalf("%s office %s", p.Name, p.Office)
		}
		if prev, ok := offices[p.Office]; ok {
			t.Fatalf("office %s used by %s and %s", p.Office, prev, p.Name)
		}
		offices[p.Office] = p.Name
		raw, err := os.ReadFile("testdata/jma/" + p.Office + ".json")
		if err != nil || len(raw) == 0 {
			t.Fatalf("%s fixture %v", p.Office, err)
		}
		with := p.Name + "県"
		switch p.Name {
		case "北海道":
			with = "北海道"
		case "東京":
			with = "東京都"
		case "大阪", "京都":
			with = p.Name + "府"
		}
		got, ok := LookupPlace(with)
		if !ok || got.Name != p.Name || got.Office != p.Office {
			t.Fatalf("%s -> %+v %v", with, got, ok)
		}
		city, ok := LookupPlace(p.Name + "市")
		if !ok || city.Office != p.Office {
			t.Fatalf("%s市 -> %+v %v", p.Name, city, ok)
		}
	}
	for _, c := range cities {
		got, ok := LookupPlace(c.Name)
		if !ok || got.Name != c.Name {
			t.Fatalf("city %s -> %+v %v", c.Name, got, ok)
		}
		pref, _ := LookupPlace(c.Pref)
		if got.Office != pref.Office {
			t.Fatalf("%s office %s want %s", c.Name, got.Office, pref.Office)
		}
	}
	tokyo, ok := LookupPlace("東京都")
	if !ok || tokyo.Name != "東京" || tokyo.Office != "130000" {
		t.Fatalf("tokyo %+v", tokyo)
	}
	kyoto, ok := LookupPlace("京都府")
	if !ok || kyoto.Name != "京都" || kyoto.Office != "260000" {
		t.Fatalf("kyoto %+v", kyoto)
	}
}

func TestWeatherAskUsesSameTable(t *testing.T) {
	for alias, hit := range aliases {
		if utf8.RuneCountInString(alias) < 2 {
			continue
		}
		body := alias + "の天気を教えて"
		if utf8.RuneCountInString(body) > 24 {
			body = alias + "の天気"
		}
		got, ok := weatherAsk(body)
		if !ok || got != hit.Label {
			t.Fatalf("%s -> %q %v want %s", body, got, ok, hit.Label)
		}
	}
	if got, ok := weatherAsk("東京都の天気"); !ok || got != "東京" {
		t.Fatalf("tokyo %q %v", got, ok)
	}
	if _, ok := weatherAsk("今日はいい天気だね"); ok {
		t.Fatal("chat matched")
	}
}

func TestWeatherAskCasual(t *testing.T) {
	for _, body := range []string{"天気おしえて", "最新の天気", "最新の天気おしえて", "天気どう", "天気は？", "ルナリア 最新の天気おしえて"} {
		got, ok := weatherAsk(body)
		if !ok || got != "" {
			t.Fatalf("%s -> %q %v", body, got, ok)
		}
	}
	if _, ok := weatherAsk("今日はいい天気だね"); ok {
		t.Fatal("chat matched")
	}
}

func TestWeatherFollowPlace(t *testing.T) {
	tool, args, ok := RouteContext("じゃあ愛知で", "どこの天気を見る？", time.Now(), time.UTC)
	if !ok || tool != "weather" || !strings.Contains(string(args), "愛知") {
		t.Fatalf("%s %s %v", tool, args, ok)
	}
	if _, _, ok := RouteContext("じゃあ愛知で", "ちょっと待ってて、すぐ調べてくる", time.Now(), time.UTC); ok {
		t.Fatal("unrelated follow-up matched")
	}
	toyohashi, ok := LookupPlace("豊橋")
	if !ok || toyohashi.Office != "230000" || toyohashi.Area != "東部" {
		t.Fatalf("%+v", toyohashi)
	}
}

func TestChooseGeoPrefersJapanAndPrefecture(t *testing.T) {
	qs := geoQueries("豊橋")
	if len(qs) != 4 || qs[0] != "豊橋" || qs[1] != "豊橋市" || qs[2] != "豊橋町" || qs[3] != "豊橋村" {
		t.Fatalf("%v", qs)
	}
	if got := geoQueries("豊橋市"); len(got) != 1 {
		t.Fatalf("%v", got)
	}
	hit, ok := chooseGeo([]geoCandidate{
		{Name: "Toyohashi", Country: "US", Admin1: "California", Lat: 1, Lon: 1},
		{Name: "豊橋", Country: "JP", Admin1: "北海道", Lat: 43, Lon: 142},
		{Name: "豊橋市", Country: "JP", Admin1: "愛知県", Lat: 34.77, Lon: 137.39},
	}, "愛知")
	if !ok || hit.Admin1 != "愛知県" {
		t.Fatalf("%+v %v", hit, ok)
	}
	place := placeFromGeo("豊橋", hit)
	if place.Office != "230000" || place.Area != "東部" {
		t.Fatalf("%+v", place)
	}
}

func TestParseHomeAomori(t *testing.T) {
	name, ok := ParseHome("あたしの地域は青森")
	if !ok || name != "青森" {
		t.Fatalf("%q %v", name, ok)
	}
	name, ok = ParseHome("あたしの地域は青森県")
	if !ok || name != "青森" {
		t.Fatalf("ken %q %v", name, ok)
	}
	var saved string
	reg := &Registry{HomeSave: func(ctx context.Context, user, place string) error {
		saved = place
		return nil
	}}
	line, err := reg.Remember(context.Background(), "user", "青森県")
	if err != nil || saved != "青森" || !strings.Contains(line, "青森") {
		t.Fatalf("%s %q %v", line, saved, err)
	}
}
