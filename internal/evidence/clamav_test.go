package evidence

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func fakeClamAV(t *testing.T, response string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil { t.Fatal(err) }
	t.Cleanup(func(){ _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil { return }
		defer conn.Close()
		buf := make([]byte, 9)
		if _, err := io.ReadFull(conn, buf); err != nil { return }
		if string(buf) != "zVERSION\x00" { return }
		_, _ = fmt.Fprintln(conn, "ClamAV 1.4.0/12345")
		streamCommand := make([]byte, len("zINSTREAM\x00"))
		if _, err := io.ReadFull(conn, streamCommand); err != nil { return }
		if string(streamCommand) != "zINSTREAM\x00" { return }
		for {
			var size [4]byte
			if _, err := io.ReadFull(conn, size[:]); err != nil { return }
			n := binary.BigEndian.Uint32(size[:])
			if n == 0 { break }
			if _, err := io.CopyN(io.Discard, conn, int64(n)); err != nil { return }
		}
		_, _ = fmt.Fprintln(conn, response)
	}()
	return ln.Addr().String()
}

func TestClamAVScannerCleanVerdict(t *testing.T) {
	address := fakeClamAV(t, "stream: OK")
	scanner := ClamAVScanner{Address:address,Timeout:time.Second}
	got, err := scanner.Scan(context.Background(), strings.NewReader("jpeg"), 4)
	if err != nil { t.Fatal(err) }
	if got.Verdict != "clean" || got.Scanner != "clamav" || got.Version == "" { t.Fatalf("unexpected result: %+v",got) }
}

func TestClamAVScannerRejectsInfectedFile(t *testing.T) {
	address := fakeClamAV(t, "stream: Eicar-Test-Signature FOUND")
	scanner := ClamAVScanner{Address:address,Timeout:time.Second}
	got, err := scanner.Scan(context.Background(), strings.NewReader("virus"), 5)
	if err != ErrMalwareDetected || got.Verdict != "infected" { t.Fatalf("expected infected verdict, got %+v, %v",got,err) }
}

func TestClamAVScannerFailsClosedWhenUnavailable(t *testing.T) {
	scanner := ClamAVScanner{Address:"127.0.0.1:1",Timeout:100*time.Millisecond}
	if _, err := scanner.Scan(context.Background(), strings.NewReader("x"), 1); err == nil || !strings.Contains(err.Error(),"unavailable") {
		t.Fatalf("expected scanner unavailable error, got %v",err)
	}
}

func TestClamAVScannerRejectsSizeMismatch(t *testing.T) {
	address := fakeClamAV(t, "stream: OK")
	scanner := ClamAVScanner{Address:address}
	if _, err := scanner.Scan(context.Background(), strings.NewReader("too long"), 2); err != ErrUnsupportedFile {
		t.Fatalf("expected size mismatch rejection, got %v",err)
	}
}
