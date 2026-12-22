package main

import (
	"bytes"
	"io"
	"testing"

	proto "github.com/tarmac-project/protobuf-go/sdk/http"
	"github.com/tarmac-project/sdk/httpclient"
	"github.com/tarmac-project/sdk/logging"
)

func TestReleaseResponse(t *testing.T) {
	// v0.10.0 encodes the content-type map value as a string.
	wire := []byte("\x0a\x03\x08\xc8\x01\x10\xc8\x01\x1a\x18\x0a\x0ccontent-type\x12\x08text/csv\x22\x03csv")
	wire, err := withoutHeaders(wire)
	if err != nil {
		t.Fatal(err)
	}
	var response proto.HTTPClientResponse
	if err := response.UnmarshalVT(wire); err != nil {
		t.Fatal(err)
	}
	if response.GetCode() != 200 || !bytes.Equal(response.GetBody(), []byte("csv")) {
		t.Fatalf("unexpected response %v", &response)
	}
}

func TestInvalidResponseFraming(t *testing.T) {
	for _, wire := range [][]byte{{0x1a, 4, 0}, {0x22, 0x80}} {
		if _, err := withoutHeaders(wire); err == nil {
			t.Fatalf("accepted truncated field %x", wire)
		}
	}
}

type snapshotClient struct {
	httpclient.Client
	status int
	body   []byte
}

func (c snapshotClient) Get(string) (*httpclient.Response, error) {
	return &httpclient.Response{StatusCode: c.status, Body: io.NopCloser(bytes.NewReader(c.body))}, nil
}

type snapshotLogger struct{ logging.Client }

func (snapshotLogger) Info(string)  {}
func (snapshotLogger) Error(string) {}

func TestRejectIncompleteSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   []byte
	}{
		{"complete rows only", 200, []byte("id,ident,type,name\n6523,00A,heliport,Total RF Heliport\n")},
		{"partial content", 206, []byte("id,ident")},
		{"oversize", 200, make([]byte, (16<<20)+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := Function{http: snapshotClient{status: tc.status, body: tc.body}, logging: snapshotLogger{}}
			if data, err := f.Handler(nil); err == nil || data != nil {
				t.Fatalf("unexpected %d bytes, error %v", len(data), err)
			}
		})
	}
}
