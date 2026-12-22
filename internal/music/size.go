package music

import (
	"regexp"
	"slices"
	"strconv"

	"github.com/theo-bnts/aiosources/internal/model"
)

var musicBitsRE = regexp.MustCompile(`(?i)(?:^|\D)(16|24|32)[ ._-]?b|(?:^|\D)(16|24)[-/](?:44|48|88|96|176|192)`)
var musicSampleRE = regexp.MustCompile(`(?i)(?:^|\D)(44|48|88|96|176|192)(?:[., ]?\d{1,3})?[ ._-]?k?hz|(?:16|24)[-/](44|48|88|96|176|192)`)

var musicDSDRE = regexp.MustCompile(`(?i)SACD|DS[DT]`)

const (
	musicMaxTrackMinutes = 8
	musicMinTrackMinutes = 1
)

// CanHaveSize reports whether a release can have the size of a torrent. An album
// and its title song often share a name and a year, but no single fills several
// hundred megabytes. Track counts describe one disc, so they never limit an
// album. Unknown values never exclude.
func (r Release) CanHaveSize(size int64, info model.MusicInformation) bool {
	least, most := r.bytesPerMinute()
	if size <= 0 || most == 0 || len(info.TrackCounts) == 0 {
		return true
	}
	return size >= int64(slices.Min(info.TrackCounts))*musicMinTrackMinutes*least &&
		(info.PrimaryType == "album" || size <= int64(slices.Max(info.TrackCounts))*musicMaxTrackMinutes*most)
}

// bytesPerMinute returns the range of the declared format, up to uncompressed
// stereo sound or six channels of DSD.
func (r Release) bytesPerMinute() (int64, int64) {
	switch r.Kind {
	case "mp3":
		return 64_000 / 8 * 60, 320_000 / 8 * 60
	case "lossless":
		bits, rate := 24, 48_000
		if match := musicBitsRE.FindStringSubmatch(r.format); match != nil {
			bits, _ = strconv.Atoi(match[1] + match[2])
			if bits > 16 {
				rate = 192_000
			}
		}
		if match := musicSampleRE.FindStringSubmatch(r.format); match != nil {
			rate, _ = strconv.Atoi(match[1] + match[2])
			rate = (rate + 1) * 1000
		}
		if musicDSDRE.MatchString(r.format) {
			return 2_000_000, 6 * 2_822_400 / 8 * 60
		}
		return 2_000_000, int64(bits) / 8 * int64(rate) * 2 * 60
	}
	return 0, 0
}
