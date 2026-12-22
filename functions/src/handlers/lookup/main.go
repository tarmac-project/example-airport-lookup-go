/*
This function is a lookup request handler function. When a request is received, this function is called and will parse
the incoming request, look up the requested airport from the cache, on cache miss, find the requested data in the
database, and provide it back as a response to the request.
*/
package main

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"

	sdk "github.com/tarmac-project/sdk"
	"github.com/tarmac-project/sdk/kv"
	"github.com/tarmac-project/sdk/logging"
	sdksql "github.com/tarmac-project/sdk/sql"
	"github.com/valyala/fastjson"
)

var localCodePattern = regexp.MustCompile(`^[A-Za-z0-9]{1,8}$`)

// Function is the main function object that will be initialized
// and called by the Tarmac SDK.
type Function struct {
	sdk     *sdk.SDK
	logging logging.Client
	kv      kv.Client
	sql     sdksql.Client
}

type airportRecord struct {
	LocalCode string `json:"local_code"`
	Name      string `json:"name"`
	Country   string `json:"country"`
	Emoji     string `json:"emoji"`
	Type      string `json:"type"`
	TypeEmoji string `json:"type_emoji"`
	Status    string `json:"status"`
}

// Handler is the entry point for the function and will be called
// when a request is received.
func (f *Function) Handler(payload []byte) ([]byte, error) {
	localCode, err := parseLocalCode(payload)
	if err != nil {
		return errorResponse("validation", "", fmt.Errorf("local_code is required")), nil
	}

	validatedLocalCode, err := validateLocalCode(localCode)
	if err != nil {
		return errorResponse("validation", localCode, err), nil
	}

	cache, err := f.kv.Get(validatedLocalCode)
	if err == nil && fastjson.GetString(cache, "local_code") == validatedLocalCode {
		return successResponse("cache", string(cache)), nil
	}
	if err != nil {
		f.logging.Debug(
			fmt.Sprintf("cache lookup miss or error for %s: %s", validatedLocalCode, err),
		)
	}

	airportJSON, err := f.queryAirport(validatedLocalCode)
	if err != nil {
		return handleAirportQueryError(validatedLocalCode, err, f.logging), nil
	}

	err = f.kv.Set(validatedLocalCode, airportJSON)
	if err != nil {
		f.logging.Error(fmt.Sprintf("error setting cache value: %s", err))
	}

	return successResponse("sql", string(airportJSON)), nil
}

func parseLocalCode(payload []byte) (string, error) {
	localCode := fastjson.GetString(payload, "local_code")
	if localCode == "" {
		return "", fmt.Errorf("local_code is required")
	}

	return localCode, nil
}

func (f *Function) queryAirport(localCode string) ([]byte, error) {
	query := fmt.Sprintf(
		`SELECT local_code, name, iso_country AS country, emoji, type, type_emoji, status FROM airports WHERE local_code = "%s"`,
		localCode,
	)
	data, err := f.sql.Query(query)
	if err != nil {
		return nil, fmt.Errorf("sql_query: %w", err)
	}
	// Tarmac encodes a nil SQL result slice as JSON null.
	if len(data.Data) == 0 || string(data.Data) == "null" || string(data.Data) == "[]" {
		return nil, fmt.Errorf("sql_query: airport not found")
	}

	decoded, err := decodeData(data.Data)
	if err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}

	if decoded["local_code"] == "" {
		return nil, fmt.Errorf("decode: missing airport code")
	}

	airport := airportRecord{
		LocalCode: decoded["local_code"],
		Name:      decoded["name"],
		Country:   decoded["country"],
		Emoji:     decoded["emoji"],
		Type:      decoded["type"],
		TypeEmoji: decoded["type_emoji"],
		Status:    decoded["status"],
	}

	return []byte(formatAirportJSON(airport)), nil
}

func handleAirportQueryError(localCode string, err error, logger logging.Client) []byte {
	errText := err.Error()

	switch {
	case strings.HasPrefix(errText, "sql_query:"):
		logger.Error(fmt.Sprintf("error querying database for %s: %s", localCode, err))
		return errorResponse("sql_query", localCode, trimStagePrefix(err))
	case strings.HasPrefix(errText, "decode:"):
		logger.Error(fmt.Sprintf("error decoding data for %s: %s", localCode, err))
		return errorResponse("decode", localCode, trimStagePrefix(err))
	default:
		logger.Error(fmt.Sprintf("error encoding airport response for %s: %s", localCode, err))
		return errorResponse("encode", localCode, trimStagePrefix(err))
	}
}

func trimStagePrefix(err error) error {
	msg := err.Error()

	switch {
	case strings.HasPrefix(msg, "sql_query: "):
		return fmt.Errorf("%s", strings.TrimPrefix(msg, "sql_query: "))
	case strings.HasPrefix(msg, "decode: "):
		return fmt.Errorf("%s", strings.TrimPrefix(msg, "decode: "))
	case strings.HasPrefix(msg, "encode: "):
		return fmt.Errorf("%s", strings.TrimPrefix(msg, "encode: "))
	default:
		return err
	}
}

func successResponse(source, airportJSON string) []byte {
	return []byte(fmt.Sprintf(
		`{"ok":true,"source":%s,"airport":%s}`,
		jsonString(source),
		jsonObjectOrString(airportJSON),
	))
}

func errorResponse(stage, localCode string, err error) []byte {
	errMessage := ""
	if err != nil {
		errMessage = err.Error()
	}

	return []byte(fmt.Sprintf(
		`{"ok":false,"stage":%s,"local_code":%s,"error":%s}`,
		jsonString(stage),
		jsonString(localCode),
		jsonString(errMessage),
	))
}

func formatAirportJSON(airport airportRecord) string {
	return fmt.Sprintf(
		`{"local_code":%s,"name":%s,"country":%s,"emoji":%s,"type":%s,"type_emoji":%s,"status":%s}`,
		jsonString(airport.LocalCode),
		jsonString(airport.Name),
		jsonString(airport.Country),
		jsonString(airport.Emoji),
		jsonString(airport.Type),
		jsonString(airport.TypeEmoji),
		jsonString(airport.Status),
	)
}

func jsonObjectOrString(value string) string {
	trimmed := strings.TrimSpace(value)
	if fastjson.Validate(trimmed) == nil && strings.HasPrefix(trimmed, "{") {
		return trimmed
	}

	return jsonString(value)
}

func jsonString(value string) string {
	var b strings.Builder
	b.Grow(len(value) + 2)
	b.WriteByte('"')

	for _, r := range value {
		switch r {
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				b.WriteString(`\u00`)
				b.WriteByte(hexChars[byte(r)>>4])
				b.WriteByte(hexChars[byte(r)&0x0f])
				continue
			}
			b.WriteRune(r)
		}
	}

	b.WriteByte('"')

	return b.String()
}

const hexChars = "0123456789abcdef"

func validateLocalCode(localCode string) (string, error) {
	if !localCodePattern.MatchString(localCode) {
		return "", fmt.Errorf("local_code must match [A-Za-z0-9] and be 1-8 characters")
	}

	// Redis keys must match the uppercase codes written by seed and load.
	return strings.ToUpper(localCode), nil
}

// decodeData decodes the data from the database and returns a map of the fields
func decodeData(data []byte) (map[string]string, error) {
	fields := []string{"local_code", "name", "country", "emoji", "type", "type_emoji", "status"}
	rsp := make(map[string]string)

	for _, field := range fields {
		v, err := base64.StdEncoding.DecodeString(fastjson.GetString(data, "0", field))
		if err != nil {
			return nil, fmt.Errorf("error decoding %s: %w", field, err)
		}
		rsp[field] = string(v)
	}
	return rsp, nil
}

// Initialize sets up SDK and clients required by the lookup function.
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

	f.logging, err = logging.New(logging.Config{
		SDKConfig: cfg,
	})
	if err != nil {
		return
	}

	f.kv, err = kv.New(kv.Config{
		SDKConfig: cfg,
	})
	if err != nil {
		return
	}

	f.sql, err = sdksql.New(sdksql.Config{
		SDKConfig: cfg,
	})
	if err != nil {
		return
	}
}
