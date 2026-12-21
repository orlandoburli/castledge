package library

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Kind is what a file was classified as.
type Kind string

const (
	// KindMovie is a standalone film.
	KindMovie Kind = "movie"

	// KindEpisode is a single episode of a series.
	KindEpisode Kind = "episode"

	// KindUnknown is a video file that could not be classified. It is
	// still indexed and still playable.
	KindUnknown Kind = "unknown"
)

// Name is the parsed form of a filename.
type Name struct {
	// Kind is what the file was classified as.
	Kind Kind

	// Title is the cleaned title.
	Title string

	// SortTitle is the title with any leading article removed, for
	// sorting.
	SortTitle string

	// Year is the year in the filename, if there was one.
	Year int

	// Season is the season number, for an episode.
	Season int

	// Episode is the episode number, for an episode.
	Episode int

	// EpisodeNumbers holds every episode number when a file carries
	// several, as in "S01E01E02".
	EpisodeNumbers []int

	// Quality carries the release tags found in the name, such as
	// "1080p" or "bluray".
	Quality []string

	// Audio carries the audio tags, such as "dts" or "ac3".
	Audio []string

	// ReleaseGroup is the trailing group name, if there was one.
	ReleaseGroup string

	// Edition is an edition tag, such as "extended" or "remastered".
	Edition string
}

// episodePatterns match a season and episode number.
//
// These cover the conventions in real libraries: "S01E02", "S01.E02",
// "S01_E02", "1x02", and "Season 1 Episode 2".
//
// Go's regexp engine has no negative lookahead, so the patterns avoid it.
var episodePatterns = []*regexp.Regexp{
	// S01E02, S01.E02, S01_E02, s01e02
	regexp.MustCompile(`(?i)(?:^|[^a-z0-9])s(?P<season>\d{1,3})[\s._-]*e(?P<episode>\d{1,4})`),
	// 1x02
	regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?P<season>\d{1,2})x(?P<episode>\d{1,4})`),
	// Season 1 Episode 2
	regexp.MustCompile(`(?i)season[\s._-]*(?P<season>\d{1,3})[\s._-]*episode[\s._-]*(?P<episode>\d{1,4})`),
}

// multiEpisodePattern matches a run of episode numbers, as in "E01E02".
var multiEpisodePattern = regexp.MustCompile(`(?i)e(\d{1,4}(?:e\d{1,4})+)`)

// yearPattern matches a year in brackets or parentheses.
var yearPattern = regexp.MustCompile(`[\[(](?P<year>(?:19|20)\d{2})[\])]`)

// bareYearPattern matches a standalone year.
//
// The year must not be followed by more digits, so "1080p" is not read as
// the year 1080, and it must stand alone, so "Blade Runner 2049" keeps its
// number as part of the title.
var bareYearPattern = regexp.MustCompile(`(?:^|[\s._\-(])(?P<year>(?:19|20)\d{2})(?:$|[\s._\-)])`)

// seasonFolderPattern matches a season directory name.
var seasonFolderPattern = regexp.MustCompile(`(?i)^(?:season|s)[._\s-]*(?P<season>\d{1,3})$`)

// specialsFolderPattern matches a specials directory.
var specialsFolderPattern = regexp.MustCompile(`(?i)^(?:specials?|extras?|season\s*0|s00)$`)

// releaseGroupPattern matches a trailing release group, as in "-GROUP".
var releaseGroupPattern = regexp.MustCompile(`-([A-Za-z0-9]{2,})(?:\[[^\]]*\])?$`)

// trailingNotePattern matches a trailing note that follows the release
// group, as in "x264-RK - Dual Audio + Legenda".
var trailingNotePattern = regexp.MustCompile(`\s+-\s+[^-]+$`)

// mixedCaseGroupPattern matches a trailing run of letters and digits that is
// not preceded by a dash, as in "MkvCage" or "ShAaNiG".
var mixedCaseGroupPattern = regexp.MustCompile(`(?:^|[\s._])([A-Za-z0-9]{3,})$`)

// bracketPattern matches a bracketed group.
var bracketPattern = regexp.MustCompile(`[\[\(\{][^\]\)\}]*[\]\)\}]`)

// qualityTags are the release tags stripped from a title.
//
// The list is built from what actually appears in real libraries. A tag
// that is not listed stays in the title, which is the safe failure: a title
// with an extra word is still findable, but a title missing a word is not.
var qualityTags = map[string]bool{
	// Resolution
	"2160p": true, "1080p": true, "720p": true, "480p": true,
	"4k": true, "uhd": true, "8k": true, "sd": true,
	// Source
	"bluray": true, "blu-ray": true, "bdrip": true, "brrip": true,
	"bdremux": true, "remux": true, "web-dl": true, "webdl": true,
	"webrip": true, "hdtv": true, "dvdrip": true, "dvd-r": true,
	"cam": true, "ts": true, "hdrip": true, "dvd": true,
	// Codec
	"x264": true, "x265": true, "h.264": true, "h264": true,
	"h.265": true, "h265": true, "hevc": true, "avc": true, "av1": true,
	"vp9": true, "divx": true, "xvid": true,
	// Colour and depth
	"10bit": true, "10-bit": true, "8bit": true, "8-bit": true,
	"hdr": true, "hdr10": true, "dv": true, "dolby vision": true,
	"sdr": true,
	// Audio
	"atmos": true, "truehd": true, "dts-hd": true, "dtshd": true,
	"dts": true, "ddp": true, "dd": true, "ac3": true, "eac3": true,
	"aac": true, "flac": true, "opus": true, "mp3": true,
	"lpcm": true, "pcm": true,
	// Channels, in the forms that appear
	"5.1": true, "2.0": true, "7.1": true, "6ch": true, "2ch": true,
	"dd5.1": true, "dd2.0": true, "dd7.1": true, "c3": true, "c6": true,
	"dual": true, "multi": true,
	// Editions
	"extended": true, "uncut": true, "remastered": true, "imax": true,
	"theatrical": true, "final cut": true, "directors cut": true,
	// Misc
	"repack": true, "proper": true, "internal": true, "limited": true,
	"subbed": true, "dubbed": true, "hc": true, "korsub": true,
	"readnfo": true, "nfo": true,
	// Scene tags that end up in filenames
	"mkvcage": true, "rartv": true, "ggt": true,
}

// audioTags are the subset of quality tags that describe audio.
var audioTags = map[string]bool{
	"atmos": true, "truehd": true, "dts-hd": true, "dtshd": true,
	"dts": true, "ddp": true, "dd": true, "ac3": true, "eac3": true,
	"aac": true, "flac": true, "opus": true, "mp3": true, "lpcm": true,
	"pcm": true,
}

// editionTags are the subset that describe an edition.
var editionTags = map[string]bool{
	"extended": true, "uncut": true, "remastered": true, "imax": true,
	"theatrical": true, "final cut": true, "directors cut": true,
}

// ParseName extracts the title, year, and episode information from a
// filename.
//
// It works on the base name without the extension. The classification is
// deliberately forgiving: a file that cannot be understood is still
// classified as a movie rather than being discarded, because a playable file
// the user cannot find is worse than a file with an ugly title.
func ParseName(base string) Name {
	n := Name{Kind: KindMovie}

	s := base

	// The season and episode come first.
	//
	// They have to be found before the release group, because the
	// group pattern would otherwise swallow the episode marker: in
	// "The Wire S02E13" the trailing run of capitals and digits is
	// "S02E13", which looks exactly like a release group.
	// A run of episode numbers, as in "E01E02".
	if m := multiEpisodePattern.FindStringSubmatch(s); m != nil {
		for _, part := range strings.Split(strings.ToUpper(m[1]), "E") {
			if part == "" {
				continue
			}
			if v, err := strconv.Atoi(part); err == nil {
				n.EpisodeNumbers = append(n.EpisodeNumbers, v)
			}
		}
	}

	// The season and episode.
	for _, pattern := range episodePatterns {
		m := pattern.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		season, ep := -1, -1
		for i, name := range pattern.SubexpNames() {
			switch name {
			case "season":
				season, _ = strconv.Atoi(m[i])
			case "episode":
				ep, _ = strconv.Atoi(m[i])
			}
		}
		if ep < 0 {
			continue
		}
		n.Kind = KindEpisode
		n.Season = season
		n.Episode = ep
		if len(n.EpisodeNumbers) > 1 {
			n.EpisodeNumbers[0] = ep
		}
		// Remove the match so it does not end up in the title.
		s = removeFirst(s, m[0])
		break
	}

	// The release group, once the episode marker is safely out of
	// the way.
	//
	// A group is a run of capitals and digits, with or without a
	// preceding dash: "MkvCage", "ShAaNiG", "-RK". It is followed
	// by either the end of the name or a trailing note such as
	// "- Dual Audio + Legenda".
	//
	// The group has to be found before the note, so the note is cut
	// off first.
	if note := trailingNotePattern.FindStringIndex(s); note != nil {
		s = s[:note[0]]
	}
	if loc := releaseGroupPattern.FindStringSubmatchIndex(s); loc != nil {
		n.ReleaseGroup = s[loc[2]:loc[3]]
		s = s[:loc[0]] + " " + s[loc[1]:]
	} else if loc := mixedCaseGroupPattern.FindStringSubmatchIndex(s); loc != nil {
		candidate := s[loc[2]:loc[3]]
		if hasInnerCapital(candidate) {
			n.ReleaseGroup = candidate
			s = s[:loc[0]] + " " + s[loc[1]:]
		}
	}
	// Whatever is left after the group is a note, not a title.
	s = stripTrailingNote(s)

	// The year. A bracketed year is reliable; a bare one has to stand
	// alone, because "Blade Runner 2049" is a title.
	if m := yearPattern.FindStringSubmatch(s); m != nil {
		n.Year, _ = strconv.Atoi(m[1])
		s = removeFirst(s, m[0])
	} else if m := bareYearPattern.FindStringSubmatch(s); m != nil {
		// A bare year is a hint, not a fact.
		//
		// "Alien.Covenant.2017.1080p" has a release year, and
		// "Blade Runner 2049.1080p" has a sequel number. The
		// filename alone cannot tell them apart: both are a number
		// followed by a resolution.
		//
		// The number is kept in the title as well as recorded as
		// the year. Keeping it costs nothing, because the metadata
		// provider replaces the title and the year when it matches.
		// Removing it would lose "2049" from "Blade Runner 2049"
		// for good.
		//
		// The hint is still worth having: it narrows the metadata
		// search, which is what makes matching a film with a common
		// title tractable.
		if isStandaloneYear(s, m[0], m[1]) {
			n.Year, _ = strconv.Atoi(m[1])
		}
	}

	// Now the title: whatever is left, with the tags removed.
	n.Title = cleanTitle(s)
	n.SortTitle = SortKey(n.Title)
	n.Quality = detectTagsIn(n.Title, qualityTags)
	n.Audio = detectTagsIn(n.Title, audioTags)
	n.Edition = detectEdition(n.Title)
	return n
}

// removeFirst removes the first occurrence of sub from s, replacing it
// with a space.
func removeFirst(s, sub string) string {
	i := strings.Index(s, sub)
	if i < 0 {
		return s
	}
	return s[:i] + " " + s[i+len(sub):]
}

// cleanTitle strips the release tags and normalises the separators.
//
// The name is split into tokens first and the tags are matched against
// whole tokens. Doing it the other way round — finding a tag inside the
// string and cutting it out — lets a tag like "7.1" match across two
// neighbouring tokens, which turns "2017.1080p" into "201 080p".
//
// The bracketed groups are removed wholesale: in a name like
// "Avengers Endgame (2019) [2160p] [4K] [BluRay] [5.1] [YTS.MX]" every
// bracketed group is a tag.
func cleanTitle(s string) string {
	// Remove the bracketed groups first.
	s = bracketPattern.ReplaceAllString(s, " ")

	// Split on the separators that join words in a release name.
	//
	// A hyphen is a separator too, but "WEB-DL" and "DD5.1" are single
	// tags that contain one. The hyphenated tags are protected before
	// the split and restored afterwards.
	protected, tags := protectHyphenatedTags(s)
	raw := strings.FieldsFunc(protected, func(r rune) bool {
		return r == '.' || r == '_' || r == ' ' || r == '\t' || r == '-'
	})

	kept := make([]string, 0, len(raw))
	for _, tok := range raw {
		// A protected tag is dropped as a whole.
		if isProtectedTag(tok, tags) {
			continue
		}
		tok = restoreHyphenatedTag(tok, tags)
		if isTag(tok) {
			continue
		}
		if tok != "" {
			kept = append(kept, tok)
		}
	}

	return strings.TrimSpace(strings.Join(kept, " "))
}

// tagPlaceholder surrounds a protected tag so the tokeniser leaves it
// alone. The character cannot appear in a filename.
const tagPlaceholder = "\x00"

// protectHyphenatedTags replaces the hyphenated tags with a placeholder that
// survives the token split.
//
// The placeholder carries an index rather than the tag itself, because the
// tag still contains the hyphen that the split would break on.
func protectHyphenatedTags(s string) (string, map[string]string) {
	protected := make(map[string]string)
	i := 0
	for tag := range qualityTags {
		// A tag with a separator in it has to be protected, or the
		// split breaks it in two: "DD5.1" becomes "DD5" and "1".
		if !strings.ContainsAny(tag, "-.") {
			continue
		}
		placeholder := fmt.Sprintf("%s%d%s", tagPlaceholder, i, tagPlaceholder)
		if strings.Contains(strings.ToLower(s), strings.ToLower(tag)) {
			protected[placeholder] = tag
			s = replaceFoldBounded(s, tag, placeholder)
			i++
		}
	}
	return s, protected
}

// restoreHyphenatedTag puts a protected tag back into a token.
func restoreHyphenatedTag(tok string, protected map[string]string) string {
	for placeholder, tag := range protected {
		if strings.Contains(tok, placeholder) {
			return strings.ReplaceAll(tok, placeholder, tag)
		}
	}
	return tok
}

// replaceFoldBounded replaces every case-insensitive occurrence of old with
// new, but only where it stands as a whole word.
//
// The boundary matters: without it, the tag "7.1" is found inside
// "2017.1080p" and the filename is mangled.
func replaceFoldBounded(s, old, new string) string {
	lowerOld := strings.ToLower(old)
	var b strings.Builder
	b.Grow(len(s))

	rest := s
	for {
		lowerRest := strings.ToLower(rest)
		i := strings.Index(lowerRest, lowerOld)
		if i < 0 {
			b.WriteString(rest)
			return b.String()
		}

		// The match must stand on its own. A digit or a word
		// character either side disqualifies it, because "7.1" is
		// found inside "2017.1080p" otherwise.
		startOK := i == 0 || !(isWordByte(rest[i-1]) || isDigit(rest[i-1]))
		end := i + len(lowerOld)
		endOK := end >= len(rest) || !(isWordByte(rest[end]) || isDigit(rest[end]))

		if !startOK || !endOK {
			// Copy up to the match and skip past it, so the scan
			// always makes progress.
			b.WriteString(rest[:end])
			rest = rest[end:]
			continue
		}

		b.WriteString(rest[:i])
		b.WriteString(new)
		rest = rest[end:]
	}
}

// isDigit reports whether a byte is a digit.
func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// isWordByte reports whether a byte is part of a word.
//
// The separators in a release name are not word bytes, so a tag has to be
// bounded by them or by the ends of the string.
func isWordByte(b byte) bool {
	return b == 'a' || b == 'z' || b == 'A' || b == 'Z' || b == '_'
}

// stripTrailingNote removes a trailing note from a title.
//
// A note is a run of words after a dash, at the very end: "Dual Audio +
// Legenda". It is descriptive rather than part of the title.
func stripTrailingNote(s string) string {
	s = strings.TrimSpace(s)
	// A note is at least two words, or one word containing a space.
	idx := strings.LastIndex(s, " - ")
	if idx <= 0 {
		return s
	}
	note := strings.TrimSpace(s[idx+3:])
	if note == "" || !strings.ContainsAny(note, " ") {
		// A single word after a dash is a release group, handled
		// elsewhere.
		return s
	}
	return strings.TrimSpace(s[:idx])
}

// isProtectedTag reports whether a token is one of the protected tags.
func isProtectedTag(tok string, protected map[string]string) bool {
	for placeholder := range protected {
		if strings.Contains(tok, placeholder) {
			return true
		}
	}
	return false
}

// isTag reports whether a token is a release tag.
func isTag(token string) bool {
	lower := strings.ToLower(strings.Trim(token, "._-"))
	return qualityTags[lower]
}

// detectTagsIn returns the tags from a title that are in the given set.
func detectTagsIn(title string, set map[string]bool) []string {
	words := strings.Fields(strings.ToLower(title))
	var found []string
	for _, w := range words {
		w = strings.Trim(w, "._-")
		if set[w] {
			found = append(found, w)
		}
	}
	return found
}

// detectEdition returns the edition tag in a title, if there is one.
func detectEdition(title string) string {
	for _, w := range strings.Fields(strings.ToLower(title)) {
		w = strings.Trim(w, "._-")
		if editionTags[w] {
			return w
		}
	}
	return ""
}

// hasInnerCapital reports whether a word contains a capital letter that is
// not its first.
//
// That is what makes a release group: "ShAaNiG" and "MkvCage" have capitals
// in the middle, while a tag like "6CH" or "WEB" does not.
func hasInnerCapital(s string) bool {
	for i, r := range s {
		if i > 0 && r >= 'A' && r <= 'Z' {
			return true
		}
	}
	return false
}

// isStandaloneYear reports whether a bare year stands on its own.
//
// It must not follow a word directly: "Blade Runner 2049" is a title, and
// stripping the number would leave "Blade Runner".
//
// The match includes the separator before the year, so the character that
// matters is the one before the digits.
func isStandaloneYear(s, match, year string) bool {
	idx := strings.Index(s, match)
	if idx < 0 {
		return false
	}
	// The position of the year within the match.
	yearOffset := strings.Index(strings.ToLower(match), strings.ToLower(year))
	if yearOffset < 0 {
		return false
	}
	before := idx + yearOffset
	if before == 0 {
		return true
	}
	last := s[before-1]
	return strings.ContainsRune("._- ([", rune(last))
}

// SortKey returns the title with any leading article removed, for sorting.
func SortKey(title string) string {
	lower := strings.ToLower(strings.TrimSpace(title))
	for _, article := range []string{"the ", "a ", "an "} {
		if strings.HasPrefix(lower, article) {
			return strings.TrimSpace(title[len(article):])
		}
	}
	return strings.TrimSpace(title)
}

// SeasonFromFolder derives a season number from a directory name.
//
// It returns 0 for a specials folder, and -1 when the name is not a season
// folder.
func SeasonFromFolder(name string) int {
	if specialsFolderPattern.MatchString(name) {
		return 0
	}
	if m := seasonFolderPattern.FindStringSubmatch(name); m != nil {
		v, err := strconv.Atoi(m[1])
		if err == nil {
			return v
		}
	}
	return -1
}
