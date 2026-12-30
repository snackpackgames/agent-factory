package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func loadSchemaMap(t *testing.T, relPath string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(relPath)
	if err != nil {
		t.Fatalf("read schema %s: %v", relPath, err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("parse schema %s: %v", relPath, err)
	}
	return m
}

func yamlStructKeys(t reflect.Type) []string {
	var keys []string
	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("yaml")
		if tag == "" || tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if name != "" {
			keys = append(keys, name)
		}
	}
	sort.Strings(keys)
	return keys
}

func schemaPropKeys(t *testing.T, obj map[string]any) []string {
	t.Helper()
	props, ok := obj["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema object missing properties map: %+v", obj)
	}
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func digObject(t *testing.T, root map[string]any, path ...string) map[string]any {
	t.Helper()
	cur := root
	for _, seg := range path {
		next, ok := cur[seg].(map[string]any)
		if !ok {
			t.Fatalf("schema path %v missing object at %q", path, seg)
		}
		cur = next
	}
	return cur
}

// TestJSONSchemasMatchGoDSLTypes guarantees that Go YAML structs and JSON schemas
// stay in exact lockstep (every Go YAML tag exists in the schema and vice versa,
// and every ProviderType in code matches the schema enum).
func TestJSONSchemasMatchGoDSLTypes(t *testing.T) {
	factorySchema := loadSchemaMap(t, filepath.Join("..", "..", "schemas", "factory.schema.json"))
	envSchema := loadSchemaMap(t, filepath.Join("..", "..", "schemas", "environment.schema.json"))
	autoSchema := loadSchemaMap(t, filepath.Join("..", "..", "schemas", "automation.schema.json"))

	// 1. ProviderType enum lockstep.
	provTypeObj := digObject(t, factorySchema, "$defs", "providerConfig", "properties", "type")
	rawEnum, ok := provTypeObj["enum"].([]any)
	if !ok {
		t.Fatalf("factory.schema.json providerConfig.type missing enum")
	}
	schemaTypes := make([]string, len(rawEnum))
	for i, v := range rawEnum {
		schemaTypes[i] = v.(string)
	}
	sort.Strings(schemaTypes)
	if want := SupportedProviderTypes(); !reflect.DeepEqual(schemaTypes, want) {
		t.Fatalf("provider type enum drift: schema=%v, Go=%v", schemaTypes, want)
	}

	// 2. Struct-to-schema property lockstep across all 3 schemas.
	checks := []struct {
		name   string
		goType reflect.Type
		obj    map[string]any
	}{
		{"Factory", reflect.TypeOf(Factory{}), factorySchema},
		{"FactoryMetadata", reflect.TypeOf(FactoryMetadata{}), digObject(t, factorySchema, "properties", "metadata")},
		{"ProviderConfig", reflect.TypeOf(ProviderConfig{}), digObject(t, factorySchema, "$defs", "providerConfig")},
		{"DefaultsConfig", reflect.TypeOf(DefaultsConfig{}), digObject(t, factorySchema, "properties", "defaults")},
		{"CredentialRef", reflect.TypeOf(CredentialRef{}), digObject(t, factorySchema, "properties", "credentials", "items")},
		{"GuardrailsConfig", reflect.TypeOf(GuardrailsConfig{}), digObject(t, factorySchema, "properties", "guardrails")},
		{"StandardsConfig", reflect.TypeOf(StandardsConfig{}), digObject(t, factorySchema, "properties", "standards")},
		{"RuleConfig", reflect.TypeOf(RuleConfig{}), digObject(t, factorySchema, "properties", "standards", "properties", "rules", "items")},
		{"BoundaryConfig", reflect.TypeOf(BoundaryConfig{}), digObject(t, factorySchema, "properties", "standards", "properties", "boundaries", "items")},
		{"DuplicatesConfig", reflect.TypeOf(DuplicatesConfig{}), digObject(t, factorySchema, "properties", "standards", "properties", "duplicates")},
		{"DefaultsPermissions", reflect.TypeOf(PermissionsConfig{}), digObject(t, factorySchema, "properties", "defaults", "properties", "permissions")},
		{"AutomationPermissions", reflect.TypeOf(PermissionsConfig{}), digObject(t, autoSchema, "properties", "permissions")},
		{"VerifyStep", reflect.TypeOf(VerifyStep{}), digObject(t, factorySchema, "$defs", "verifyStep")},

		{"Environment", reflect.TypeOf(Environment{}), envSchema},
		{"EnvironmentMetadata", reflect.TypeOf(EnvironmentMetadata{}), digObject(t, envSchema, "properties", "metadata")},
		{"SandboxConfig", reflect.TypeOf(SandboxConfig{}), digObject(t, envSchema, "properties", "sandbox")},
		{"SourceMount", reflect.TypeOf(SourceMount{}), digObject(t, envSchema, "properties", "sandbox", "properties", "sources", "items")},
		{"NetworkConfig", reflect.TypeOf(NetworkConfig{}), digObject(t, envSchema, "properties", "sandbox", "properties", "network")},
		{"AllowlistRule", reflect.TypeOf(AllowlistRule{}), digObject(t, envSchema, "properties", "sandbox", "properties", "network", "properties", "allowlist", "items")},

		{"Automation", reflect.TypeOf(Automation{}), autoSchema},
		{"AutomationMetadata", reflect.TypeOf(AutomationMetadata{}), digObject(t, autoSchema, "properties", "metadata")},
		{"RuntimeConfig", reflect.TypeOf(RuntimeConfig{}), digObject(t, autoSchema, "properties", "runtime")},
		{"PromptConfig", reflect.TypeOf(PromptConfig{}), digObject(t, autoSchema, "properties", "prompt")},
		{"ObjectiveConfig", reflect.TypeOf(ObjectiveConfig{}), digObject(t, autoSchema, "properties", "objective")},
		{"OutputConfig", reflect.TypeOf(OutputConfig{}), digObject(t, autoSchema, "properties", "output")},
		{"EvidenceConfig", reflect.TypeOf(EvidenceConfig{}), digObject(t, autoSchema, "properties", "output", "properties", "evidence", "items")},
		{"EvidenceAssertion", reflect.TypeOf(EvidenceAssertion{}), digObject(t, autoSchema, "properties", "output", "properties", "evidence", "items", "properties", "assertions", "items")},
	}

	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) {
			goKeys := yamlStructKeys(c.goType)
			sKeys := schemaPropKeys(t, c.obj)
			if !reflect.DeepEqual(goKeys, sKeys) {
				t.Errorf("%s schema drift:\n  Go struct keys: %v\n  JSON schema:    %v", c.name, goKeys, sKeys)
			}
		})
	}
}

// TestAllExamplesLoadCleanly ensures every example directory under examples/*/.agent-factory
// remains valid as the DSL evolves.
func TestAllExamplesLoadCleanly(t *testing.T) {
	matches, err := filepath.Glob(filepath.Join("..", "..", "examples", "*", ".agent-factory"))
	if err != nil {
		t.Fatalf("glob examples: %v", err)
	}
	if len(matches) == 0 {
		t.Fatal("no example .agent-factory directories found")
	}
	for _, dir := range matches {
		t.Run(filepath.Base(filepath.Dir(dir)), func(t *testing.T) {
			lf, err := Load(dir, LoadOptions{})
			if err != nil {
				t.Fatalf("Load(%s) failed: %v", dir, err)
			}
			if len(lf.Automations) == 0 {
				t.Fatalf("example %s loaded 0 automations", dir)
			}
		})
	}
}
