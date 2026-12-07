package gemini

import (
	"encoding/json"
	"testing"
)

func FuzzTriggerWireDecoding(f *testing.F) {
	f.Add(`{"id":"t1","interaction":{"input":"hi","environment":{"type":"remote","env":{"A":"1"}}}}`)
	f.Add(`{"id":"t2","interaction":{"input":{"type":"text","text":"x"},"environment":{"type":"remote","env":["A=1","B=2=3"]}}}`)
	f.Add(`{"id":"t3","interaction":{"input":[{"type":"text","text":"y"}],"environment":{"type":"remote","env":[{"K":{"value":"V"}}]}}}`)
	f.Add(`{"id":"t4","interaction":{"input":null,"environment":{"type":"remote","env":null}}}`)
	f.Add(`{}`)
	f.Add(`not json`)

	f.Fuzz(func(t *testing.T, raw string) {
		var tr Trigger
		_ = json.Unmarshal([]byte(raw), &tr)
		if tr.Interaction.Environment.Env != nil {
			_, _ = json.Marshal(tr.Interaction.Environment.Env)
		}
		if tr.Interaction.Input != nil {
			_, _ = json.Marshal(tr.Interaction.Input)
		}
	})
}
