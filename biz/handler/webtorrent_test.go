package handler

import (
	"encoding/json"
	"testing"

	"github.com/PBH-BTN/trunker/biz/model"
)

func TestOptionalLeftAnnounceField(t *testing.T) {
	tests := []struct {
		name string
		msg  string
		want int64
	}{
		{name: "missing", msg: `{"action":"announce"}`, want: -1},
		{name: "null", msg: `{"action":"announce","left":null}`, want: -1},
		{name: "explicit zero", msg: `{"action":"announce","left":0}`, want: 0},
		{name: "positive", msg: `{"action":"announce","left":123}`, want: 123},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req model.AnnounceRequest
			if err := json.Unmarshal([]byte(tt.msg), &req); err != nil {
				t.Fatal(err)
			}
			if got := req.LeftOr(-1); got != tt.want {
				t.Fatalf("left = %d, want %d", got, tt.want)
			}
		})
	}
}
