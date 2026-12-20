package media

import (
	"path/filepath"
	"strings"
)

// ContentTypeFor maps a file extension to the MIME type a DLNA renderer
// expects.
//
// The mapping is deliberately conservative. A renderer that receives a type
// it does not recognise rejects the resource, so for containers where
// renderers disagree, the most widely accepted value wins.
func ContentTypeFor(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".mkv":
		return "video/x-matroska"
	case ".webm":
		return "video/webm"
	case ".avi":
		return "video/x-msvideo"
	case ".mov":
		return "video/quicktime"
	case ".ts", ".m2ts", ".mts", ".trp", ".tp":
		return "video/vnd.dlna.mpeg-tts"
	case ".mpg", ".mpeg", ".m2v":
		return "video/mpeg"
	case ".wmv":
		return "video/x-ms-wmv"
	case ".flv":
		return "video/x-flv"
	case ".vob":
		return "video/dvd"
	case ".3gp":
		return "video/3gpp"
	case ".ogv":
		return "video/ogg"
	case ".m4a":
		return "audio/mp4"
	case ".mp3":
		return "audio/mpeg"
	case ".flac":
		return "audio/flac"
	case ".aac":
		return "audio/aac"
	case ".ogg":
		return "audio/ogg"
	case ".wav":
		return "audio/L16"
	case ".opus":
		return "audio/ogg"
	case ".srt":
		return "text/srt"
	case ".vtt":
		return "text/vtt; charset=utf-8"
	case ".ass", ".ssa":
		return "text/x-ssa"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	default:
		return "application/octet-stream"
	}
}
