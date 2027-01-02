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

// bodyField is one top-level (or nested-object) field of a JSON
// object body, in body order.
type bodyField struct {
	name string
	raw  json.RawMessage
}

// objectFields returns the fields of a JSON object in body
// order. A non-object value (including null) yields no fields.
// Callers have already strict-decoded the body, so it is one
// JSON value.
func objectFields(data []byte) []bodyField {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil
	}
	var fields []bodyField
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
		fields = append(fields, bodyField{name: key, raw: raw})
	}
	return fields
}

// lastField returns the raw value of the last field matching
// name. Matching uses strings.EqualFold because encoding/json
// matches struct fields case-insensitively with Unicode folding
// ({"TOTAL":5} and {"\u017ftatus":null} both fill their struct
// field), and a duplicated field keeps its last occurrence in
// the struct decode; the presence checks below must resolve
// names exactly the same way or a trailing null could hide
// behind an earlier value or a folded spelling.
func lastField(fields []bodyField, name string) (json.RawMessage, bool) {
	var raw json.RawMessage
	found := false
	for _, f := range fields {
		if strings.EqualFold(f.name, name) {
			raw, found = f.raw, true
		}
	}
	return raw, found
}

// hasRequiredFields reports whether every named top-level field
// is present with a non-null value. The generated request types
// use plain values for required fields (api.QuestCreate.Name,
// api.Fame.Total, api.GameDate.Date, api.CollectedDelta.Delta),
// which cannot tell a missing or null field from a present zero
// value — and a null after a value ({"name":"x","name":null})
// leaves the earlier value in place. This check keeps the
// strict missing/null rejection the handwritten pointer fields
// had.
func hasRequiredFields(body []byte, names ...string) bool {
	fields := objectFields(body)
	for _, name := range names {
		raw, ok := lastField(fields, name)
		if !ok || string(raw) == "null" {
			return false
		}
	}
	return true
}

// hasNestedRequiredFields is hasRequiredFields for the fields of
// a nested object (the delivery of a quest creation). A
// duplicated parent object merges into the same struct in the
// decode, so fields are resolved across every occurrence in
// body order; a null parent resets the merged fields, matching
// the pointer going nil before a later object refills it.
func hasNestedRequiredFields(body []byte, parent string, names ...string) bool {
	var merged []bodyField
	for _, f := range objectFields(body) {
		if !strings.EqualFold(f.name, parent) {
			continue
		}
		if string(f.raw) == "null" {
			merged = nil
			continue
		}
		merged = append(merged, objectFields(f.raw)...)
	}
	for _, name := range names {
		raw, ok := lastField(merged, name)
		if !ok || string(raw) == "null" {
			return false
		}
	}
	return true
}

// hasNullField reports whether any named top-level field's last
// occurrence is an explicit null. The generated api.QuestPatch
// collapses absent and null into one nil pointer, but PATCH
// rejects null instead of treating it as "leave unchanged".
func hasNullField(body []byte, names ...string) bool {
	fields := objectFields(body)
	for _, name := range names {
		if raw, ok := lastField(fields, name); ok && string(raw) == "null" {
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
