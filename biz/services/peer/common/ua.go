package common

import (
	"unique"
	"unicode/utf8"

	"github.com/PBH-BTN/trunker/biz/config"
)

const MaxUALength = 256

type UAHandle = unique.Handle[string]

func DisableSaveUA() bool {
	return config.AppConfig != nil && config.AppConfig.Tracker.DisableSaveUA
}

func TruncateUA(s string) string {
	if len(s) <= MaxUALength {
		return s
	}
	n := MaxUALength
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func TruncateUABytes(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	n := len(b)
	if n > MaxUALength {
		n = MaxUALength
		for n > 0 && !utf8.RuneStart(b[n]) {
			n--
		}
	}
	return string(b[:n])
}

func MakeUA(ua string) UAHandle {
	if ua == "" {
		return UAHandle{}
	}
	return unique.Make(TruncateUA(ua))
}

func UAValue(h UAHandle) string {
	var zero UAHandle
	if h == zero {
		return ""
	}
	return h.Value()
}
