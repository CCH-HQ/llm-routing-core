// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package xaispeech

import (
	"bytes"
	"encoding/binary"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
)

func audioSeconds(audio []byte, out audioformat.SpeechOutput) (float64, bool) {
	switch out.Format {
	case audioformat.FormatPCM:
		if out.SampleRate <= 0 {
			return 0, false
		}
		return float64(len(audio)) / 2 / float64(out.SampleRate), true
	case audioformat.FormatMulaw, audioformat.FormatAlaw:
		if out.SampleRate <= 0 {
			return 0, false
		}
		return float64(len(audio)) / float64(out.SampleRate), true
	case audioformat.FormatWAV:
		return wavSeconds(audio)
	case audioformat.FormatMP3:
		return mp3Seconds(audio)
	}
	return 0, false
}

func wavSeconds(audio []byte) (float64, bool) {
	if len(audio) < 12 || !bytes.Equal(audio[:4], []byte("RIFF")) || !bytes.Equal(audio[8:12], []byte("WAVE")) {
		return 0, false
	}
	var byteRate uint32
	for rest := audio[12:]; len(rest) >= 8; {
		id, size := string(rest[:4]), binary.LittleEndian.Uint32(rest[4:8])
		body := rest[8:]
		switch id {
		case "fmt ":
			if size < 16 || len(body) < 16 {
				return 0, false
			}
			byteRate = binary.LittleEndian.Uint32(body[8:12])
		case "data":
			if byteRate == 0 {
				return 0, false
			}
			n := uint64(size)
			if n == 0 || n > uint64(len(body)) {
				n = uint64(len(body))
			}
			return float64(n) / float64(byteRate), true
		}

		next := uint64(size) + uint64(size&1)
		if next > uint64(len(body)) {
			return 0, false
		}
		rest = body[next:]
	}
	return 0, false
}

var (
	mp3BitratesV1 = [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	mp3BitratesV2 = [16]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
	mp3RatesV1    = [4]int{44100, 48000, 32000, 0}
	mp3RatesV2    = [4]int{22050, 24000, 16000, 0}
	mp3RatesV25   = [4]int{11025, 12000, 8000, 0}
)

func mp3Frame(data []byte) (size, samples, rate int, mono, crc, ok bool) {
	if len(data) < 4 || data[0] != 0xFF || data[1]&0xE0 != 0xE0 || (data[1]>>1)&3 != 1 {
		return 0, 0, 0, false, false, false
	}
	version := (data[1] >> 3) & 3
	bitrates, rates, samples := mp3BitratesV1, mp3RatesV1, 1152
	switch version {
	case 1:
		return 0, 0, 0, false, false, false
	case 2:
		bitrates, rates, samples = mp3BitratesV2, mp3RatesV2, 576
	case 0:
		bitrates, rates, samples = mp3BitratesV2, mp3RatesV25, 576
	}
	bitrate, rate := bitrates[data[2]>>4], rates[(data[2]>>2)&3]
	if bitrate == 0 || rate == 0 {
		return 0, 0, 0, false, false, false
	}
	size = samples/8*bitrate*1000/rate + int((data[2]>>1)&1)
	return size, samples, rate, data[3]>>6 == 3, data[1]&1 == 0, true
}

func mp3InfoFrame(frame []byte, samples int, mono, crc bool) bool {
	offset := 4 + 32
	switch {
	case samples == 1152 && mono, samples == 576 && !mono:
		offset = 4 + 17
	case samples == 576:
		offset = 4 + 9
	}
	if crc {
		offset += 2
	}
	if len(frame) < offset+4 {
		return false
	}
	tag := string(frame[offset : offset+4])
	return tag == "Xing" || tag == "Info"
}

func mp3Seconds(audio []byte) (float64, bool) {
	if len(audio) >= 10 && bytes.Equal(audio[:3], []byte("ID3")) {

		skip := 10 + int(audio[6]&0x7F)<<21 + int(audio[7]&0x7F)<<14 + int(audio[8]&0x7F)<<7 + int(audio[9]&0x7F)
		if audio[5]&0x10 != 0 {
			skip += 10
		}
		if skip > len(audio) {
			return 0, false
		}
		audio = audio[skip:]
	}
	var seconds float64
	frames := 0
	for i := 0; i+4 <= len(audio); {
		size, samples, rate, mono, crc, ok := mp3Frame(audio[i:])
		if !ok || i+size > len(audio) {
			i++
			continue
		}
		if frames > 0 || !mp3InfoFrame(audio[i:i+size], samples, mono, crc) {
			seconds += float64(samples) / float64(rate)
		}
		frames++
		i += size
	}
	return seconds, frames > 0
}
