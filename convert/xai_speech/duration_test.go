// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package xaispeech

import (
	"encoding/binary"
	"math"
	"testing"

	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
)

func mpegFrame(version, bitrateIndex, rateIndex int, padding bool) []byte {
	second := byte(0xFB)
	bitrates, rates, samples := mp3BitratesV1, mp3RatesV1, 1152
	if version == 2 {
		second, bitrates, rates, samples = 0xF3, mp3BitratesV2, mp3RatesV2, 576
	}
	third := byte(bitrateIndex<<4 | rateIndex<<2)
	size := samples / 8 * bitrates[bitrateIndex] * 1000 / rates[rateIndex]
	if padding {
		third |= 2
		size++
	}
	frame := make([]byte, size)
	copy(frame, []byte{0xFF, second, third, 0x64})
	return frame
}

func TestPropertyMP3Seconds(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		version := rapid.SampledFrom([]int{1, 2}).Draw(rt, "version")
		bitrateIndex := rapid.IntRange(1, 14).Draw(rt, "bitrate_index")
		rateIndex := rapid.IntRange(0, 2).Draw(rt, "rate_index")
		frames := rapid.IntRange(1, 12).Draw(rt, "frames")
		rates, samples := mp3RatesV1, 1152
		if version == 2 {
			rates, samples = mp3RatesV2, 576
		}
		var file []byte
		if rapid.Bool().Draw(rt, "id3v2") {
			file = append(file, 'I', 'D', '3', 4, 0, 0, 0, 0, 0, 5, 'l', 'a', 'm', 'p', 's')
		}
		if rapid.Bool().Draw(rt, "info_frame") {
			info := mpegFrame(version, bitrateIndex, rateIndex, false)

			offset := 4 + 32
			if version == 2 {
				offset = 4 + 17
			}
			if len(info) >= offset+4 {
				copy(info[offset:], "Info")
				file = append(file, info...)
			}
		}
		for i := range frames {
			file = append(file, mpegFrame(version, bitrateIndex, rateIndex, i%2 == 1)...)
		}
		if rapid.Bool().Draw(rt, "id3v1") {
			file = append(file, append([]byte("TAG"), make([]byte, 125)...)...)
		}
		got, ok := audioSeconds(file, audioformat.SpeechOutput{Format: audioformat.FormatMP3})
		want := float64(frames*samples) / float64(rates[rateIndex])
		if !ok || math.Abs(got-want) > 1e-9 {
			rt.Fatalf("mp3 duration = %v (ok=%v), want %v", got, ok, want)
		}
	})
}

func TestPropertyWAVSeconds(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		rate := rapid.SampledFrom([]int{8000, 16000, 24000, 48000}).Draw(rt, "rate")
		samples := rapid.IntRange(1, 4000).Draw(rt, "samples")
		u32 := func(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }
		u16 := func(v uint16) []byte { return binary.LittleEndian.AppendUint16(nil, v) }
		file := append([]byte("RIFF"), u32(0)...)
		file = append(file, "WAVEfmt "...)
		file = append(file, u32(16)...)
		file = append(file, u16(1)...)
		file = append(file, u16(1)...)
		file = append(file, u32(uint32(rate))...)
		file = append(file, u32(uint32(rate*2))...)
		file = append(file, u16(2)...)
		file = append(file, u16(16)...)
		if rapid.Bool().Draw(rt, "list_chunk") {
			file = append(file, "LIST"...)
			file = append(file, u32(5)...)
			file = append(file, "books\x00"...)
		}
		size := uint32(samples * 2)
		if rapid.Bool().Draw(rt, "streamed") {
			size = 0xFFFFFFFF
		}
		file = append(file, "data"...)
		file = append(file, u32(size)...)
		file = append(file, make([]byte, samples*2)...)
		got, ok := audioSeconds(file, audioformat.SpeechOutput{Format: audioformat.FormatWAV})
		want := float64(samples) / float64(rate)
		if !ok || math.Abs(got-want) > 1e-9 {
			rt.Fatalf("wav duration = %v (ok=%v), want %v", got, ok, want)
		}
	})
}

func TestAudioSecondsRejectsUnreadableAudio(t *testing.T) {
	for _, out := range []audioformat.SpeechOutput{{Format: audioformat.FormatMP3}, {Format: audioformat.FormatWAV}, {Format: audioformat.FormatOpus}, {Format: audioformat.FormatPCM}} {
		if _, ok := audioSeconds([]byte("a teapot, not audio"), out); ok {
			t.Fatalf("%s: a duration was read from text", out.Format)
		}
	}
}
