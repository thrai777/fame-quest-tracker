package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/thrai777/fame-quest-tracker/internal/api"
)

// writeSaveError answers a failed saveLocked: 409 when another
// instance wrote first (the client should reload), else 500.
func writeSaveError(w http.ResponseWriter, err error) {
	if errors.Is(err, errVersionConflict) {
		writeError(w, http.StatusConflict, "データが更新されています。再読み込みしてください")
		return
	}
	log.Printf("データの保存に失敗しました: %v", err)
	writeError(w, http.StatusInternalServerError, "データの保存に失敗しました")
}

// optional distinguishes a field that is absent from one that is
// present with a zero value or an explicit null. The edit (PUT)
// body needs all three: absent means "leave unchanged", a present
// zero value (points 0, route "") is a real edit, and null is
// rejected for every field except delivery, where it removes the
// delivery. The generated api.QuestEdit type collapses absent and
// null into one nil pointer, so the edit body and its base check
// stay handwritten on optional instead of using the generated
// type.
type optional[T any] struct {
	set   bool
	null  bool
	value T
}

func (o *optional[T]) UnmarshalJSON(data []byte) error {
	// Reset first: a duplicated field in the body decodes into
	// the same optional twice, and the last occurrence must win
	// outright (e.g. {"delivery":null,"delivery":{...}} is an
	// edit, not a removal left over from the first occurrence).
	o.set = true
	o.null = false
	var zero T
	o.value = zero
	if string(data) == "null" {
		o.null = true
		return nil
	}
	return json.Unmarshal(data, &o.value)
}

// deliveryEdit is the delivery object of an edit (PUT) body. Pointer
// fields distinguish missing/null from a present value. collected
// is not accepted: the count is
// preserved (clamped to the new required) when a delivery is
// edited, and moved through the count endpoints instead.
type deliveryEdit struct {
	Item     *string `json:"item"`
	Required *int    `json:"required"`
}

// UnmarshalJSON decodes strictly so unknown fields (collected
// included) are rejected, matching the top-level strict decode.
func (d *deliveryEdit) UnmarshalJSON(data []byte) error {
	type plain deliveryEdit
	var p plain
	if err := decodeStrictJSON(data, &p); err != nil {
		return err
	}
	*d = deliveryEdit(p)
	return nil
}

// readBodyLimited reads the whole body, rejecting anything over
// limit bytes. Reading first (one byte past the limit, so an
// over-limit body is detected) instead of decoding straight from
// the stream matters: Decode stops after the first JSON value, so
// trailing bytes past the limit would otherwise slip through.
func readBodyLimited(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "リクエストボディが不正です")
		return nil, false
	}
	if int64(len(body)) > limit {
		writeError(w, http.StatusBadRequest, "リクエストボディが大きすぎます")
		return nil, false
	}
	return body, true
}

// decodeStrictJSON decodes one JSON value from body into v,
// rejecting unknown fields and any trailing data after the value.
func decodeStrictJSON(body []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("JSONの後に余分なデータがあります")
	}
	return nil
}

// bodyFields returns the top-level fields of a JSON object body,
// keyed by lower-cased field name. Keys are read in body order
// and a duplicated field keeps its last occurrence, matching how
// the struct decode into the generated types resolves duplicates
// and case variants (encoding/json matches field names
// case-insensitively, so {"TOTAL":5} filled the old pointer
// field and must keep counting as a present total). A
// non-object body (including null) yields no fields. Callers
// have already strict-decoded the body, so it is one JSON value.
func bodyFields(body []byte) map[string]json.RawMessage {
	dec := json.NewDecoder(bytes.NewReader(body))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil
	}
	fields := map[string]json.RawMessage{}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil
		}
		fields[strings.ToLower(key)] = raw
	}
	return fields
}

// hasRequiredFields reports whether every named field is present
// with a non-null value. The generated request types use plain
// values for required fields (api.Fame.Total, api.GameDate.Date,
// api.CollectedDelta.Delta), which cannot tell a missing or null
// field from a present zero value; this check keeps the strict
// missing/null rejection the handwritten pointer fields had.
func hasRequiredFields(body []byte, names ...string) bool {
	fields := bodyFields(body)
	for _, name := range names {
		raw, ok := fields[strings.ToLower(name)]
		if !ok || string(raw) == "null" {
			return false
		}
	}
	return true
}

// hasNullField reports whether any named field is present with an
// explicit null. The generated api.QuestPatch collapses absent
// and null into one nil pointer, but PATCH rejects null instead
// of treating it as "leave unchanged".
func hasNullField(body []byte, names ...string) bool {
	fields := bodyFields(body)
	for _, name := range names {
		if raw, ok := fields[strings.ToLower(name)]; ok && string(raw) == "null" {
			return true
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, api.Error{Error: message})
}
