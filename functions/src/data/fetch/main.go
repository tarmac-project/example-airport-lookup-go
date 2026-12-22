/*
This function fetches airport data from a remote CSV file via HTTP and returns it to the application. It is designed
for reuse throughout the application.
*/
package main

import (
	"crypto/sha256"
	"fmt"
	"io"

	protobuf "github.com/aperturerobotics/protobuf-go-lite"
	sdk "github.com/tarmac-project/sdk"
	"github.com/tarmac-project/sdk/httpclient"
	"github.com/tarmac-project/sdk/logging"
	wapc "github.com/wapc/wapc-guest-tinygo"
)

const airportsCSVURL = "https://raw.githubusercontent.com/davidmegginson/ourairports-data/94e1aa5ecf4c882269de48952bcabd4f00deee78/airports.csv"
const snapshotSHA256 = "8de02b2b84e2188775173fc6b12e6efcc0a9f0266101df4171c5a2078d452f96"

// Function implements the airport CSV fetch behavior.
type Function struct {
	sdk     *sdk.SDK
	logging logging.Client
	http    httpclient.Client
}

// Handler downloads airport CSV data and returns the raw content.
func (f *Function) Handler(_ []byte) ([]byte, error) {
	f.logging.Info("downloading airports.csv")

	rsp, err := f.fetchAirportCSV()
	if err != nil {
		return nil, err
	}

	return rsp, nil
}

func (f *Function) fetchAirportCSV() ([]byte, error) {
	rsp, err := f.http.Get(airportsCSVURL)
	if err != nil {
		f.logging.Error(fmt.Sprintf("failed to get airports.csv: %v", err))
		return nil, fmt.Errorf("failed to get airports.csv: %w", err)
	}
	if rsp.Body != nil {
		defer func() {
			if closeErr := rsp.Body.Close(); closeErr != nil {
				f.logging.Warn(fmt.Sprintf("failed to close airports.csv response body: %v", closeErr))
			}
		}()
	}

	f.logging.Info(fmt.Sprintf("airports.csv downloaded with return code: %d", rsp.StatusCode))

	if rsp.StatusCode != 200 {
		f.logging.Error(
			fmt.Sprintf("airports.csv download failed with return code: %d", rsp.StatusCode),
		)
		return nil, fmt.Errorf(
			"failed to get airports.csv: http request returned %d",
			rsp.StatusCode,
		)
	}

	if rsp.Body == nil {
		f.logging.Error("airports.csv download returned empty response body")
		return nil, fmt.Errorf("failed to get airports.csv: empty response body")
	}

	body, err := io.ReadAll(io.LimitReader(rsp.Body, 16<<20))
	if err != nil {
		f.logging.Error(fmt.Sprintf("failed to read airports.csv body: %v", err))
		return nil, fmt.Errorf("failed to read airports.csv body: %w", err)
	}

	// A host response limit can cut a successful download at a valid CSV row.
	if fmt.Sprintf("%x", sha256.Sum256(body)) != snapshotSHA256 {
		return nil, fmt.Errorf("airport CSV does not match the pinned snapshot (%d bytes)", len(body))
	}
	return body, nil
}

// Initialize sets up SDK and HTTP clients required by the fetch function.
//
//go:wasmexport wapc_init
func Initialize() {
	var err error

	// Initialize Function
	f := &Function{}

	// Initialize the Tarmac SDK
	f.sdk, err = sdk.New(sdk.Config{
		Namespace: "tarmac",
		Handler:   f.Handler,
	})
	if err != nil {
		return
	}

	cfg := f.sdk.Config()

	// Initialize Logger client
	f.logging, err = logging.New(logging.Config{
		SDKConfig: cfg,
	})
	if err != nil {
		return
	}

	// Initialize HTTP client
	f.http, err = httpclient.New(httpclient.Config{
		HostCall:  fetchHostCall,
		SDKConfig: cfg,
	})
	if err != nil {
		f.logging.Error(fmt.Sprintf("failed to create HTTP client: %v", err))
		return
	}
}

// Tarmac v0.10.0 encodes headers as strings. Newer hosts send messages.
// Fetch only needs status and body, so omit the incompatible header map
// before the SDK decodes the HTTPClientResponse.
func fetchHostCall(namespace, capability, operation string, request []byte) ([]byte, error) {
	response, err := wapc.HostCall(namespace, capability, operation, request)
	if err != nil {
		return nil, err
	}
	return withoutHeaders(response)
}

func withoutHeaders(response []byte) ([]byte, error) {
	out := response[:0]
	for len(response) > 0 {
		n, err := protobuf.Skip(response)
		if err != nil {
			return nil, err
		}
		if n <= 0 || n > len(response) {
			return nil, io.ErrUnexpectedEOF
		}
		if response[0] != 3<<3|2 { // field 3, length-delimited
			out = append(out, response[:n]...)
		}
		response = response[n:]
	}
	return out, nil
}
