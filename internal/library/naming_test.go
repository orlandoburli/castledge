package library

import (
	"testing"
)

// TestParseNameRealFilenames checks the parser against names taken from a
// real library.
//
// These are the actual filenames from a Portuguese film collection, and they
// are the reason the parser is as forgiving as it is.
func TestParseNameRealFilenames(t *testing.T) {
	tests := []struct {
		file    string
		kind    Kind
		title   string
		year    int
		season  int
		episode int
	}{
		{
			file:  "Alien.Covenant.2017.1080p.BluRay.C3.6CH.MkvCage",
			kind:  KindMovie,
			title: "Alien Covenant 2017",
			year:  2017,
		},
		{
			file:  "IT.2017.1080p.HC.HDRip.x264",
			kind:  KindMovie,
			title: "IT 2017",
			year:  2017,
		},
		{
			file:  "Sausage.Party.2016.1080p.BluRay.6CH.ShAaNiG",
			kind:  KindMovie,
			title: "Sausage Party 2016",
			year:  2016,
		},
		{
			file:  "Alien.Covenant.2017.1080p.BluRay.C3.6CH.MkvCage",
			kind:  KindMovie,
			title: "Alien Covenant 2017",
			year:  2017,
		},
		{
			file:  "Avengers Endgame (2019) [2160p] [4K] [BluRay] [5.1] [YTS.MX]",
			kind:  KindMovie,
			title: "Avengers Endgame",
			year:  2019,
		},
		{
			file:  "Alita Battle Angel (2019) [WEBRip] [1080p] [YTS.LT]",
			kind:  KindMovie,
			title: "Alita Battle Angel",
			year:  2019,
		},
		{
			file:  "Angry Birds O Filme 2016 1080p BluRay x264-RK - Dual Audio + Legenda",
			kind:  KindMovie,
			title: "Angry Birds O Filme 2016",
			year:  2016,
		},
		{
			file:  "As the Gods Will 2014 1080p BRRip x264 DTS-JYK",
			kind:  KindMovie,
			title: "As the Gods Will 2014",
			year:  2014,
		},
		{
			file:  "Atomic.Blonde.2017.1080p.WEB-DL.DD5.1.H264-FGT",
			kind:  KindMovie,
			title: "Atomic Blonde 2017",
			year:  2017,
		},
		{
			file:  "Baby Driver 2017 1080p WEB-DL DD5.1 X264-CPG",
			kind:  KindMovie,
			title: "Baby Driver 2017",
			year:  2017,
		},
		{
			// A sequel number is indistinguishable from a release
			// year in the filename alone. It is recorded as a year
			// hint and kept in the title; the metadata provider
			// corrects it.
			file:  "Blade Runner 2049.1080p.WEB-DL.H264.AC3-EVO",
			kind:  KindMovie,
			title: "Blade Runner 2049",
			year:  2049,
		},
	}

	for _, tc := range tests {
		t.Run(tc.file, func(t *testing.T) {
			got := ParseName(tc.file)
			if got.Kind != tc.kind {
				t.Errorf("Kind = %q, want %q", got.Kind, tc.kind)
			}
			if got.Title != tc.title {
				t.Errorf("Title = %q, want %q", got.Title, tc.title)
			}
			if got.Year != tc.year {
				t.Errorf("Year = %d, want %d", got.Year, tc.year)
			}
		})
	}
}

// TestParseNameEpisodes checks the episode patterns.
func TestParseNameEpisodes(t *testing.T) {
	tests := []struct {
		file    string
		season  int
		episode int
		title   string
	}{
		{"Breaking.Bad.S01E02.1080p.x264", 1, 2, "Breaking Bad"},
		{"Breaking Bad S01E02 720p", 1, 2, "Breaking Bad"},
		{"Breaking.Bad.1x02.1080p", 1, 2, "Breaking Bad"},
		{"Show.Season.2.Episode.5.1080p", 2, 5, "Show"},
		{"Show.S01.E02.1080p", 1, 2, "Show"},
		{"Show.S01_E02.1080p", 1, 2, "Show"},
		{"The Wire S02E13", 2, 13, "The Wire"},
	}

	for _, tc := range tests {
		t.Run(tc.file, func(t *testing.T) {
			got := ParseName(tc.file)
			if got.Kind != KindEpisode {
				t.Errorf("Kind = %q, want episode", got.Kind)
			}
			if got.Season != tc.season {
				t.Errorf("Season = %d, want %d", got.Season, tc.season)
			}
			if got.Episode != tc.episode {
				t.Errorf("Episode = %d, want %d", got.Episode, tc.episode)
			}
			if got.Title != tc.title {
				t.Errorf("Title = %q, want %q", got.Title, tc.title)
			}
		})
	}
}

// TestParseNameKeepsEverything checks nothing is silently lost.
func TestParseNameKeepsEverything(t *testing.T) {
	// A file with no recognisable tags must still produce a title.
	got := ParseName("Some.Unknown.Movie.Name.1080p")
	if got.Kind != KindMovie {
		t.Errorf("Kind = %q, want movie", got.Kind)
	}
	if got.Title != "Some Unknown Movie Name" {
		t.Errorf("Title = %q", got.Title)
	}
}

// TestSortKey checks the article is stripped for sorting.
func TestSortKey(t *testing.T) {
	tests := map[string]string{
		"The Matrix":       "Matrix",
		"A Beautiful Mind": "Beautiful Mind",
		"An Education":     "Education",
		"Alien":            "Alien",
		"The Wire":         "Wire",
	}
	for in, want := range tests {
		if got := SortKey(in); got != want {
			t.Errorf("SortKey(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestSeasonFromFolder checks the season folder names.
func TestSeasonFromFolder(t *testing.T) {
	tests := map[string]int{
		"Season 1":  1,
		"Season 01": 1,
		"Season 10": 10,
		"S01":       1,
		"Specials":  0,
		"Extras":    0,
		"Filmes":    -1,
		"":          -1,
	}
	for name, want := range tests {
		if got := SeasonFromFolder(name); got != want {
			t.Errorf("SeasonFromFolder(%q) = %d, want %d", name, got, want)
		}
	}
}
