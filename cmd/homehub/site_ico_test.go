package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/png"
	"testing"
)

func TestSiteICO(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	ico := make([]byte, 38)
	ico[2] = 1
	ico[4] = 2
	for i, dim := range []byte{1, 2} {
		e := ico[6+i*16:]
		e[0] = dim
		e[1] = dim
		e[4] = 1
		e[6] = 32
		data := buf.Bytes()
		if i == 0 {
			data = make([]byte, 48)
			data[0] = 40
			data[4] = 1
			data[8] = 2
			data[12] = 1
			data[14] = 32
		}
		binary.LittleEndian.PutUint32(e[8:], uint32(len(data)))
		binary.LittleEndian.PutUint32(e[12:], uint32(len(ico)))
		ico = append(ico, data...)
	}
	if !validLogo(ico) {
		t.Fatal("valid icon")
	}
	a, c := navFixture(t)
	raw, _ := json.Marshal(siteSettings{Title: "Test", HubTitle: "Desk", Logo: ico})
	if w := navRequest(a, c, "/api/site-settings", string(raw), ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	w := navRequest(a, nil, "/site-logo", "", "")
	if w.Code != 200 || w.Header().Get("Content-Type") != imageType(ico) || !bytes.Equal(w.Body.Bytes(), ico) {
		t.Fatal("logo response")
	}
	for _, pos := range []int{4, 6, 14, 21, 22, 37, 38, 52, 86} {
		bad := bytes.Clone(ico)
		bad[pos] = 255
		if validLogo(bad) {
			t.Fatal("bad frame accepted", pos)
		}
	}
	if validLogo(ico[:6]) || validLogo(ico[:len(ico)-1]) {
		t.Fatal("truncated icon")
	}
}
