package main

import "testing"

func TestVersionNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"v0.11.0.150", "0.11.0.145", true}, {"0.11.0.145", "0.11.0.145", false}, {"0.12.0.1", "0.11.0.999", true},
		{"0.11.0.9", "0.11.0.10", false}, {"1.0", "0.99.0.5", true},
	} {
		if versionNewer(c.a, c.b) != c.want {
			t.Errorf("%s > %s", c.a, c.b)
		}
	}
}

func TestPickUpdate(t *testing.T) {
	var rel ghRelease
	rel.Tag = "v0.11.0.150"
	for _, n := range []string{"AristocratNET-Setup-0.11.0.150.exe", "AristocratNET-Portable-0.11.0.150-windows.zip",
		"obhod_0.11.0.150_amd64.deb", "AristocratNET-0.11.0.150-android-universal.apk", "obhod-0.11.0.150.x86_64.rpm"} {
		rel.Assets = append(rel.Assets, struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
			URL  string `json:"url"`
			DL   string `json:"browser_download_url"`
		}{Name: n, URL: "api/" + n, DL: "dl/" + n})
	}
	old := edition
	defer func() { edition = old }()
	edition = ""
	if devBuild {
		t.Skip("сборка разработчика — другие файлы")
	}
	for _, c := range []struct {
		goos      string
		installed bool
		want      string
	}{
		{"windows", true, "AristocratNET-Setup-0.11.0.150.exe"},
		{"windows", false, "AristocratNET-Portable-0.11.0.150-windows.zip"},
		{"linux", false, "obhod_0.11.0.150_amd64.deb"},
	} {
		u, ok := pickUpdate(rel, c.goos, c.installed, false)
		if !ok || u.Asset != c.want || u.url != "dl/"+c.want || u.Version != "0.11.0.150" {
			t.Errorf("%s/%v: %+v", c.goos, c.installed, u)
		}
	}
	edward := ghRelease{Tag: rel.Tag, Assets: rel.Assets[:0:0]}
	edward.Assets = append(edward.Assets, rel.Assets[0])
	edward.Assets[0].Name, edward.Assets[0].URL = "AristocratNET-Edward-Setup-0.11.0.150.exe", "api/x"
	edition = "edward"
	if u, ok := pickUpdate(edward, "windows", true, true); !ok || u.url != "api/x" {
		t.Errorf("edward: %+v", u)
	}
	if _, ok := pickUpdate(rel, "windows", true, true); ok {
		t.Error("Edward Version взяла обычный установщик")
	}
}
