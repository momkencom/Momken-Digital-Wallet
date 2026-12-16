package evidence

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

var (
	ErrScannerUnavailable = errors.New("evidence malware scanner unavailable")
	ErrMalwareDetected    = errors.New("malware detected in evidence")
	ErrUnsupportedFile    = errors.New("unsupported evidence file")
)

// ScanResult is safe to persist as scanner provenance; it contains no file data.
type ScanResult struct {
	Scanner  string
	Version  string
	Verdict  string
	ScannedAt time.Time
}

// Scanner must fail closed: only a clean verdict permits evidence to become reviewable.
type Scanner interface {
	Scan(context.Context, io.Reader, int64) (ScanResult, error)
}

// ClamAVScanner speaks ClamAV's INSTREAM protocol over a private TCP endpoint.
// It streams bounded data and never writes document bytes to disk.
type ClamAVScanner struct {
	Address string
	Timeout time.Duration
	MaxSize int64
}

func (s ClamAVScanner) Scan(ctx context.Context, src io.Reader, size int64) (ScanResult, error) {
	if src == nil || s.Address == "" || size < 1 || size > s.maxSize() {
		return ScanResult{}, ErrUnsupportedFile
	}
	timeout := s.Timeout
	if timeout <= 0 { timeout = 15 * time.Second }
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(dialCtx, "tcp", s.Address)
	if err != nil { return ScanResult{}, fmt.Errorf("%w: %v", ErrScannerUnavailable, err) }
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err = io.WriteString(conn, "zVERSION\x00"); err != nil {
		return ScanResult{}, fmt.Errorf("%w: %v", ErrScannerUnavailable, err)
	}
	versionLine, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.Contains(strings.ToLower(versionLine), "clamav") {
		return ScanResult{}, fmt.Errorf("%w: invalid scanner version response", ErrScannerUnavailable)
	}
	if _, err = io.WriteString(conn, "zINSTREAM\x00"); err != nil {
		return ScanResult{}, fmt.Errorf("%w: %v", ErrScannerUnavailable, err)
	}
	reader := io.LimitReader(src, size+1)
	buf := make([]byte, 64*1024)
	var sent int64
	for {
		n, readErr := reader.Read(buf)
		if n > 0 {
			sent += int64(n)
			if sent > size || sent > s.maxSize() { return ScanResult{}, ErrUnsupportedFile }
			var header [4]byte
			binary.BigEndian.PutUint32(header[:], uint32(n))
			if _, err = conn.Write(header[:]); err == nil {
				_, err = conn.Write(buf[:n])
			}
			if err != nil { return ScanResult{}, fmt.Errorf("%w: %v", ErrScannerUnavailable, err) }
		}
		if readErr == io.EOF { break }
		if readErr != nil { return ScanResult{}, fmt.Errorf("%w: %v", ErrScannerUnavailable, readErr) }
	}
	if sent != size { return ScanResult{}, ErrUnsupportedFile }
	if _, err = conn.Write([]byte{0,0,0,0}); err != nil {
		return ScanResult{}, fmt.Errorf("%w: %v", ErrScannerUnavailable, err)
	}
	line, err := bufio.NewReader(io.LimitReader(conn, 1024)).ReadString('\n')
	if err != nil { return ScanResult{}, fmt.Errorf("%w: invalid scanner response", ErrScannerUnavailable) }
	line = strings.TrimSpace(line)
	if strings.HasSuffix(line, "OK") {
		return ScanResult{Scanner:"clamav", Version:strings.TrimSpace(versionLine), Verdict:"clean", ScannedAt:time.Now().UTC()}, nil
	}
	if strings.Contains(line, "FOUND") {
		return ScanResult{Scanner:"clamav", Version:strings.TrimSpace(versionLine), Verdict:"infected", ScannedAt:time.Now().UTC()}, ErrMalwareDetected
	}
	return ScanResult{}, fmt.Errorf("%w: unexpected scanner response", ErrScannerUnavailable)
}

func (s ClamAVScanner) maxSize() int64 {
	if s.MaxSize <= 0 || s.MaxSize > 10<<20 { return 10 << 20 }
	return s.MaxSize
}
