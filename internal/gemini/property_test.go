package gemini

import (
	"encoding/json"
	"math/rand"
	"reflect"
	"testing"
	"testing/quick"
)

type genEnvMap map[string]string

func (genEnvMap) Generate(r *rand.Rand, _ int) reflect.Value {
	const keyChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_"
	const valChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_.:/@"
	n := 1 + r.Intn(6)
	m := make(map[string]string, n)
	for i := 0; i < n; i++ {
		kl := 2 + r.Intn(10)
		kb := make([]byte, kl)
		for j := range kb {
			kb[j] = keyChars[r.Intn(len(keyChars))]
		}
		vl := r.Intn(16)
		vb := make([]byte, vl)
		for j := range vb {
			vb[j] = valChars[r.Intn(len(valChars))]
		}
		m[string(kb)] = string(vb)
	}
	return reflect.ValueOf(genEnvMap(m))
}

func TestQuickEnvMapWireRoundTrip(t *testing.T) {
	cfg := &quick.Config{MaxCount: 250}

	err := quick.Check(func(in genEnvMap) bool {
		// 1. Canonical JSON object round-trip.
		orig := EnvMap(in)
		raw, err := json.Marshal(orig)
		if err != nil {
			return false
		}
		var decoded EnvMap
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return false
		}
		if !reflect.DeepEqual(map[string]string(decoded), map[string]string(in)) {
			return false
		}

		// 2. KEY=VAL array wire format decodes identically.
		kvList := make([]string, 0, len(in))
		for k, v := range in {
			kvList = append(kvList, k+"="+v)
		}
		arrRaw, err := json.Marshal(kvList)
		if err != nil {
			return false
		}
		var fromArr EnvMap
		if err := json.Unmarshal(arrRaw, &fromArr); err != nil {
			return false
		}
		if !reflect.DeepEqual(map[string]string(fromArr), map[string]string(in)) {
			return false
		}

		// 3. Array of {"name": k, "value": v} objects decodes identically.
		objList := make([]map[string]string, 0, len(in))
		for k, v := range in {
			objList = append(objList, map[string]string{"name": k, "value": v})
		}
		objRaw, err := json.Marshal(objList)
		if err != nil {
			return false
		}
		var fromObj EnvMap
		if err := json.Unmarshal(objRaw, &fromObj); err != nil {
			return false
		}
		return reflect.DeepEqual(map[string]string(fromObj), map[string]string(in))
	}, cfg)
	if err != nil {
		t.Fatalf("EnvMap wire round-trip failed: %v", err)
	}
}

func TestQuickInputPartsRoundTrip(t *testing.T) {
	cfg := &quick.Config{MaxCount: 200}

	err := quick.Check(func(text string) bool {
		// Plain string wire format -> InputParts{{Type: "text", Text: text}}.
		strRaw, err := json.Marshal(text)
		if err != nil {
			return false
		}
		var fromStr InputParts
		if err := json.Unmarshal(strRaw, &fromStr); err != nil {
			return false
		}
		if len(fromStr) != 1 || fromStr[0].Type != "text" || fromStr[0].Text != text {
			return false
		}

		// Canonical array round-trip.
		arrRaw, err := json.Marshal(fromStr)
		if err != nil {
			return false
		}
		var fromArr InputParts
		if err := json.Unmarshal(arrRaw, &fromArr); err != nil {
			return false
		}
		return reflect.DeepEqual(fromArr, fromStr)
	}, cfg)
	if err != nil {
		t.Fatalf("InputParts round-trip failed: %v", err)
	}
}
