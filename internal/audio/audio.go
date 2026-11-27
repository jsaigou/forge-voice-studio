package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

var AllowedExts = map[string]bool{
	".wav": true, ".mp3": true, ".flac": true, ".m4a": true, ".ogg": true,
}

var (
	ErrUnsupportedType = errors.New("unsupported audio type; use wav/mp3/flac/m4a/ogg")
	ErrTooLarge        = errors.New("audio file exceeds 15MB limit")
	ErrTooShort        = errors.New("reference audio too short (need >= 1.0s)")
	ErrTooLong         = errors.New("reference audio too long (max 30s)")
	ErrDecode          = errors.New("could not decode audio")
)

func ValidateExt(name string) (string, error) {
	ext := strings.ToLower(filepath.Ext(name))
	if !AllowedExts[ext] {
		return "", ErrUnsupportedType
	}
	return ext, nil
}

func Normalize(srcPath string) ([]byte, float64, error) {
	cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-i", srcPath,
		"-ac", "1", "-ar", "24000", "-f", "wav", "-")
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, 0, fmt.Errorf("%w: %s", ErrDecode, strings.TrimSpace(stderr.String()))
	}
	wav := out.Bytes()

	// ffmpeg can't seek back on a stdout pipe to backpatch the RIFF/data
	// chunk sizes once it knows the real ones, so it leaves the streaming
	// placeholder (0xFFFFFFFF) in both fields. Parsing that buffer's header
	// directly (as wavDuration does) reads the placeholder as a literal
	// byte count and produces a wildly wrong duration (always "too long").
	// Write the bytes to a real file and let ffprobe read the actual audio
	// to EOF instead of trusting the placeholder size.
	tmpOut, err := os.CreateTemp("", "vs-normalize-*.wav")
	if err != nil {
		return nil, 0, err
	}
	tmpOutPath := tmpOut.Name()
	defer os.Remove(tmpOutPath)
	if _, err := tmpOut.Write(wav); err != nil {
		tmpOut.Close()
		return nil, 0, err
	}
	if err := tmpOut.Close(); err != nil {
		return nil, 0, err
	}

	dur, err := probeDuration(tmpOutPath)
	if err != nil {
		return nil, 0, err
	}
	if dur < 1.0 {
		return nil, 0, ErrTooShort
	}
	if dur > 30.0 {
		return nil, 0, ErrTooLong
	}
	return wav, dur, nil
}

func Mp3FromWav(wav []byte) ([]byte, error) {
	cmd := exec.Command("ffmpeg", "-loglevel", "error", "-f", "wav", "-i", "-", "-f", "mp3", "-")
	cmd.Stdin = bytes.NewReader(wav)
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("mp3 encode failed: %s", strings.TrimSpace(stderr.String()))
	}
	return out.Bytes(), nil
}

const MaxAudioBytesConst = 15 * 1024 * 1024

func wavDuration(b []byte) (float64, error) {
	if len(b) < 44 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return 0, errors.New("not a wav")
	}
	var sampleRate uint32
	if i := bytes.Index(b[12:], []byte("fmt ")); i >= 0 {
		// fmt chunk layout from its "fmt " tag: id(4) + size(4) + audioFormat(2)
		// + numChannels(2) + sampleRate(4) + ... — sampleRate is 12 bytes past
		// the tag, not 8; off-by-4 here previously read audioFormat+numChannels
		// as the sample rate instead.
		off := 12 + i + 12
		if off+4 <= len(b) {
			sampleRate = binary.LittleEndian.Uint32(b[off : off+4])
		}
	}
	if sampleRate == 0 {
		return 0, errors.New("could not read sample rate")
	}
	if i := bytes.Index(b[12:], []byte("data")); i >= 0 {
		off := 12 + i + 4
		if off+4 <= len(b) {
			dataLen := binary.LittleEndian.Uint32(b[off : off+4])
			return float64(dataLen) / float64(sampleRate) / 2, nil
		}
	}
	return 0, errors.New("could not find data chunk")
}

func Duration(path string) (float64, error) {
	if d, err := probeDuration(path); err == nil {
		return d, nil
	}
	return wavFileDuration(path)
}

func probeDuration(path string) (float64, error) {
	cmd := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1", path)
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return 0, fmt.Errorf("ffprobe: %s", strings.TrimSpace(stderr.String()))
	}
	d, err := strconv.ParseFloat(strings.TrimSpace(out.String()), 64)
	if err != nil {
		return 0, fmt.Errorf("parse duration %q: %w", out.String(), err)
	}
	return d, nil
}

func wavFileDuration(path string) (float64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	header := make([]byte, 8192)
	n, err := io.ReadFull(f, header)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return 0, err
	}
	return wavDuration(header[:n])
}

func ReadAll(r io.Reader, limit int) ([]byte, error) {
	buf := make([]byte, 0, 4096)
	tmp := make([]byte, 4096)
	for {
		n, err := r.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if len(buf) > limit {
			return nil, ErrTooLarge
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	return buf, nil
}
