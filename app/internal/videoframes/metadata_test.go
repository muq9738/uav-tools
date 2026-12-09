package videoframes

import (
	"bytes"
	"testing"
)

func TestFrameAltitudeMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, telemetry, relative, absolute string
		millimetres                         uint32
		below                               bool
	}{
		{name: "relative only", telemetry: "GPS (120.0037, 30.2402, 21), H 34.50m", relative: "+34.500", millimetres: 34500},
		{name: "below takeoff", telemetry: "[latitude: 30.2 longitude: 120.0 rel_alt: -2.25]", relative: "-2.250", millimetres: 2250, below: true},
		{name: "at takeoff", telemetry: "GPS (120.0, 30.2, 21), H 0m", relative: "+0.000"},
		{name: "both references", telemetry: "[latitude: 30.2] [longitude: 120.0] [rel_alt: 35.0 abs_alt: -63.335]", relative: "+35.000", absolute: "-63.335", millimetres: 63335, below: true},
		{name: "sea level overrides relative", telemetry: "[latitude: 30.2 longitude: 120.0 rel_alt: 10 abs_alt: 0]", relative: "+10.000", absolute: "+0.000"},
		{name: "horizontal only", telemetry: "GPS (120.0, 30.2, 21)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cues := parseCues("1\n00:00:00,000 --> 00:00:01,000\n" + tc.telemetry)
			if len(cues) != 1 {
				t.Fatalf("got %d positions", len(cues))
			}
			data := metadata("FC7303", &cues[0], 3840, 2160, 0)
			tiff := data[10:] // APP1 marker and length, then Exif\0\0
			entry := func(offset uint32, tag uint16) []byte {
				count := int(le.Uint16(tiff[offset:]))
				for i := range count {
					pos := int(offset) + 2 + 12*i
					if le.Uint16(tiff[pos:]) == tag {
						return tiff[pos+8 : pos+12]
					}
				}
				return nil
			}
			ptr := entry(le.Uint32(tiff[4:]), 34853)
			if ptr == nil {
				t.Fatal("missing GPS IFD")
			}
			gps := le.Uint32(ptr)
			if entry(gps, 2) == nil || entry(gps, 4) == nil {
				t.Fatal("missing horizontal coordinates")
			}
			ref, value := entry(gps, 5), entry(gps, 6)
			if tc.absolute == "" && tc.relative == "" {
				if ref != nil || value != nil {
					t.Fatal("wrote EXIF GPSAltitude without a telemetry height")
				}
			} else {
				if ref == nil || value == nil || (ref[0] == 1) != tc.below {
					t.Fatal("incorrect GPS altitude reference")
				}
				r := tiff[le.Uint32(value):]
				if le.Uint32(r) != tc.millimetres || le.Uint32(r[4:]) != 1000 {
					t.Fatal("incorrect GPS altitude")
				}
			}
			for tag, want := range map[string]string{"RelativeAltitude": tc.relative, "AbsoluteAltitude": tc.absolute} {
				field := "drone-dji:" + tag + "=\""
				if bytes.Contains(data, []byte(field)) != (want != "") || want != "" && !bytes.Contains(data, []byte(field+want+"\"")) {
					t.Errorf("incorrect XMP %s, want %q", tag, want)
				}
			}
		})
	}
}
