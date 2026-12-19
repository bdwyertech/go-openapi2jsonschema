package openapi2jsonschema

import (
	"encoding/json"
	"errors"
	"math/rand"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/quick"
)

func TestConvert_SimpleOpenAPI(t *testing.T) {
	input, err := os.ReadFile("testdata/simple-openapi.json")
	if err != nil {
		t.Fatalf("reading test fixture: %v", err)
	}

	schema, err := Convert(input)
	if err != nil {
		t.Fatalf("Convert() error: %v", err)
	}

	if schema.Schema != schemaDraft202012 {
		t.Errorf("$schema = %q, want %q", schema.Schema, schemaDraft202012)
	}

	if schema.Defs == nil {
		t.Fatal("$defs is nil, expected schema definitions")
	}

	// Check that all 4 schemas are present
	expectedSchemas := []string{"Pet", "PetList", "Error", "Dog"}
	for _, name := range expectedSchemas {
		if _, ok := schema.Defs[name]; !ok {
			t.Errorf("missing schema definition: %s", name)
		}
	}
}

func TestConvert_PetSchema(t *testing.T) {
	input, err := os.ReadFile("testdata/simple-openapi.json")
	if err != nil {
		t.Fatalf("reading test fixture: %v", err)
	}

	schema, err := Convert(input)
	if err != nil {
		t.Fatalf("Convert() error: %v", err)
	}

	pet := schema.Defs["Pet"]
	if pet == nil {
		t.Fatal("Pet schema is nil")
	}

	// Type should be "object"
	if len(pet.Type.Types) != 1 || pet.Type.Types[0] != "object" {
		t.Errorf("Pet type = %v, want [object]", pet.Type.Types)
	}

	// Required should contain "name"
	if len(pet.Required) != 1 || pet.Required[0] != "name" {
		t.Errorf("Pet required = %v, want [name]", pet.Required)
	}

	// Properties should exist
	if pet.Properties == nil {
		t.Fatal("Pet properties is nil")
	}

	// Check id property
	idProp := pet.Properties["id"]
	if idProp == nil {
		t.Fatal("Pet.id property is nil")
	}
	if idProp.Format != "int64" {
		t.Errorf("Pet.id format = %q, want %q", idProp.Format, "int64")
	}
	if idProp.ReadOnly == nil || !*idProp.ReadOnly {
		t.Error("Pet.id readOnly should be true")
	}

	// Check name property constraints
	nameProp := pet.Properties["name"]
	if nameProp == nil {
		t.Fatal("Pet.name property is nil")
	}
	if nameProp.MinLength == nil || *nameProp.MinLength != 1 {
		t.Errorf("Pet.name minLength = %v, want 1", nameProp.MinLength)
	}
	if nameProp.MaxLength == nil || *nameProp.MaxLength != 100 {
		t.Errorf("Pet.name maxLength = %v, want 100", nameProp.MaxLength)
	}

	// Check additionalProperties: false
	if pet.AdditionalProperties == nil {
		t.Fatal("Pet additionalProperties is nil")
	}
	if pet.AdditionalProperties.Bool == nil || *pet.AdditionalProperties.Bool != false {
		t.Error("Pet additionalProperties should be false")
	}
}

func TestConvert_NullableField(t *testing.T) {
	input, err := os.ReadFile("testdata/simple-openapi.json")
	if err != nil {
		t.Fatalf("reading test fixture: %v", err)
	}

	schema, err := Convert(input)
	if err != nil {
		t.Fatalf("Convert() error: %v", err)
	}

	pet := schema.Defs["Pet"]
	tagProp := pet.Properties["tag"]
	if tagProp == nil {
		t.Fatal("Pet.tag property is nil")
	}

	// nullable: true should produce type: ["string", "null"]
	if len(tagProp.Type.Types) != 2 {
		t.Fatalf("Pet.tag type = %v, want [string, null]", tagProp.Type.Types)
	}
	if tagProp.Type.Types[0] != "string" || tagProp.Type.Types[1] != "null" {
		t.Errorf("Pet.tag type = %v, want [string, null]", tagProp.Type.Types)
	}
}

func TestNormalizeTypes(t *testing.T) {
	tests := []struct {
		name     string
		types    []string
		nullable bool
		want     []string
	}{
		{name: "nil nullable types", nullable: true},
		{name: "empty types", types: []string{}},
		{name: "append null", types: []string{"string"}, nullable: true, want: []string{"string", "null"}},
		{name: "existing null", types: []string{"string", "null"}, nullable: true, want: []string{"string", "null"}},
		{name: "duplicate type", types: []string{"string", "string"}, want: []string{"string"}},
		{name: "preserve first occurrence", types: []string{"null", "string", "string", "integer", "null"}, nullable: true, want: []string{"null", "string", "integer"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := slices.Clone(tt.types)
			if got := normalizeTypes(tt.types, tt.nullable); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("normalizeTypes(%v, %t) = %#v, want %#v", original, tt.nullable, got, tt.want)
			}
			if !reflect.DeepEqual(tt.types, original) {
				t.Errorf("input mutated to %v, want %v", tt.types, original)
			}
		})
	}
}

func TestConvert_EnumField(t *testing.T) {
	input, err := os.ReadFile("testdata/simple-openapi.json")
	if err != nil {
		t.Fatalf("reading test fixture: %v", err)
	}

	schema, err := Convert(input)
	if err != nil {
		t.Fatalf("Convert() error: %v", err)
	}

	pet := schema.Defs["Pet"]
	statusProp := pet.Properties["status"]
	if statusProp == nil {
		t.Fatal("Pet.status property is nil")
	}

	if len(statusProp.Enum) != 3 {
		t.Fatalf("Pet.status enum length = %d, want 3", len(statusProp.Enum))
	}

	want := []any{"available", "pending", "sold"}
	if !reflect.DeepEqual(statusProp.Enum, want) {
		t.Errorf("Pet.status enum = %#v, want %#v", statusProp.Enum, want)
	}
	for i, v := range statusProp.Enum {
		if _, ok := v.(string); !ok {
			t.Errorf("Pet.status enum[%d] type = %T, want string", i, v)
		}
	}
}

func TestConvert_RefRewriting(t *testing.T) {
	input, err := os.ReadFile("testdata/simple-openapi.json")
	if err != nil {
		t.Fatalf("reading test fixture: %v", err)
	}

	schema, err := Convert(input)
	if err != nil {
		t.Fatalf("Convert() error: %v", err)
	}

	petList := schema.Defs["PetList"]
	if petList == nil {
		t.Fatal("PetList schema is nil")
	}

	itemsProp := petList.Properties["items"]
	if itemsProp == nil {
		t.Fatal("PetList.items property is nil")
	}

	// items.items should be a $ref to #/$defs/Pet
	if itemsProp.Items == nil {
		t.Fatal("PetList.items.items is nil")
	}
	if itemsProp.Items.Ref != "#/$defs/Pet" {
		t.Errorf("PetList.items.items.$ref = %q, want %q", itemsProp.Items.Ref, "#/$defs/Pet")
	}
}

func TestConvert_AllOfComposition(t *testing.T) {
	input, err := os.ReadFile("testdata/simple-openapi.json")
	if err != nil {
		t.Fatalf("reading test fixture: %v", err)
	}

	schema, err := Convert(input)
	if err != nil {
		t.Fatalf("Convert() error: %v", err)
	}

	dog := schema.Defs["Dog"]
	if dog == nil {
		t.Fatal("Dog schema is nil")
	}

	if len(dog.AllOf) != 2 {
		t.Fatalf("Dog allOf length = %d, want 2", len(dog.AllOf))
	}

	// First allOf entry should be a $ref to Pet
	if dog.AllOf[0].Ref != "#/$defs/Pet" {
		t.Errorf("Dog allOf[0].$ref = %q, want %q", dog.AllOf[0].Ref, "#/$defs/Pet")
	}

	// Second allOf entry should have breed property
	if dog.AllOf[1].Properties == nil || dog.AllOf[1].Properties["breed"] == nil {
		t.Error("Dog allOf[1] should have breed property")
	}
}

func TestConvertSchema_SingleSchema(t *testing.T) {
	input, err := os.ReadFile("testdata/simple-openapi.json")
	if err != nil {
		t.Fatalf("reading test fixture: %v", err)
	}

	schema, err := ConvertSchema(input, "Pet")
	if err != nil {
		t.Fatalf("ConvertSchema() error: %v", err)
	}

	if schema.Ref != "#/$defs/Pet" {
		t.Errorf("root $ref = %q, want %q", schema.Ref, "#/$defs/Pet")
	}

	if schema.Defs == nil || schema.Defs["Pet"] == nil {
		t.Error("Pet should be in $defs")
	}
}

func TestConvertSchema_NotFound(t *testing.T) {
	input, err := os.ReadFile("testdata/simple-openapi.json")
	if err != nil {
		t.Fatalf("reading test fixture: %v", err)
	}

	_, err = ConvertSchema(input, "NonExistent")
	if err == nil {
		t.Error("ConvertSchema() should return error for non-existent schema")
	}
}

func TestWithSchemaID(t *testing.T) {
	input, err := os.ReadFile("testdata/simple-openapi.json")
	if err != nil {
		t.Fatalf("reading test fixture: %v", err)
	}

	schema, err := Convert(input, WithSchemaID("https://example.com/schemas"))
	if err != nil {
		t.Fatalf("Convert() error: %v", err)
	}

	if schema.ID != "https://example.com/schemas" {
		t.Errorf("$id = %q, want %q", schema.ID, "https://example.com/schemas")
	}
}

func TestConvertToJSON_ValidOutput(t *testing.T) {
	input, err := os.ReadFile("testdata/simple-openapi.json")
	if err != nil {
		t.Fatalf("reading test fixture: %v", err)
	}

	output, err := ConvertToJSON(input)
	if err != nil {
		t.Fatalf("ConvertToJSON() error: %v", err)
	}

	// Verify it's valid JSON
	var parsed map[string]any
	if err := json.Unmarshal(output, &parsed); err != nil {
		t.Fatalf("output is not valid JSON: %v", err)
	}

	// Verify $schema is present
	if parsed["$schema"] != schemaDraft202012 {
		t.Errorf("$schema = %v, want %v", parsed["$schema"], schemaDraft202012)
	}

	// Verify $defs is present
	if _, ok := parsed["$defs"]; !ok {
		t.Error("$defs missing from JSON output")
	}
}

func docWithSchemas(version string, schemas map[string]any) []byte {
	doc := map[string]any{
		"openapi": version,
		"info":    map[string]string{"title": "Test API", "version": "1.0.0"},
		"paths":   map[string]any{},
	}
	if schemas != nil {
		doc["components"] = map[string]any{"schemas": schemas}
	}
	data, err := json.Marshal(doc)
	if err != nil {
		panic(err)
	}
	return data
}

func resolvePointer(root any, ptr string) (any, bool) {
	if fragment, ok := strings.CutPrefix(ptr, "#"); ok {
		var err error
		ptr, err = url.PathUnescape(fragment)
		if err != nil {
			return nil, false
		}
	}
	if ptr == "" {
		return root, true
	}
	path, ok := strings.CutPrefix(ptr, "/")
	if !ok {
		return nil, false
	}
	for part := range strings.SplitSeq(path, "/") {
		for i := 0; i < len(part); i++ {
			if part[i] == '~' && (i+1 == len(part) || (part[i+1] != '0' && part[i+1] != '1')) {
				return nil, false
			}
		}
		key := strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		switch node := root.(type) {
		case map[string]any:
			root, ok = node[key]
			if !ok {
				return nil, false
			}
		case []any:
			index, err := strconv.Atoi(key)
			if err != nil || index < 0 || index >= len(node) || strconv.Itoa(index) != key {
				return nil, false
			}
			root = node[index]
		default:
			return nil, false
		}
	}
	return root, true
}

type typeSet []string

func (typeSet) Generate(r *rand.Rand, _ int) reflect.Value {
	types := [...]string{"string", "integer", "number", "boolean", "object", "array", "null"}
	mask := 1 + r.Intn((1<<len(types))-1)
	var set typeSet
	for i, typ := range types {
		if mask&(1<<i) != 0 {
			set = append(set, typ)
		}
	}
	return reflect.ValueOf(set)
}

type pointerName string

func (pointerName) Generate(r *rand.Rand, _ int) reflect.Value {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789.////~~~~"
	name := make([]byte, 1+r.Intn(12))
	for i := range name {
		name[i] = alphabet[r.Intn(len(alphabet))]
	}
	return reflect.ValueOf(pointerName(name))
}

// Conditions: 1.1, 1.2, 1.3.
func TestConvert_NoComponents(t *testing.T) {
	input := docWithSchemas("3.0.3", nil)
	for _, tt := range []struct {
		name    string
		convert func() (*JSONSchema, error)
		wantErr bool
	}{
		{"Convert", func() (*JSONSchema, error) { return Convert(input) }, false},
		{"ConvertSchema", func() (*JSONSchema, error) { return ConvertSchema(input, "Widget") }, true},
		{"ConvertSchemaByKindSuffix", func() (*JSONSchema, error) { return ConvertSchemaByKindSuffix(input, "Widget") }, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("panicked without components: %v", p)
				}
			}()
			root, err := tt.convert()
			if tt.wantErr {
				if root != nil || err == nil || !strings.Contains(err.Error(), "no schemas found") {
					t.Errorf("got (%+v, %v), want nil schema and a no-schemas error", root, err)
				}
				return
			}
			if err != nil || root == nil {
				t.Fatalf("got (%+v, %v), want a root schema without error", root, err)
			}
			if root.Schema != schemaDraft202012 || root.Defs != nil {
				t.Errorf("got $schema=%q, $defs=%v; want %q and nil", root.Schema, root.Defs, schemaDraft202012)
			}
		})
	}
}

// Conditions: 2.1, 2.2.
func TestConvert_NullableWithoutType(t *testing.T) {
	for _, tt := range []struct {
		name      string
		schema    map[string]any
		wantOneOf []*JSONSchema
		wantAllOf []*JSONSchema
	}{
		{
			name:   "nullable alone",
			schema: map[string]any{"nullable": true},
		},
		{
			name: "oneOf",
			schema: map[string]any{
				"nullable": true,
				"oneOf":    []any{map[string]any{"type": "string"}, map[string]any{"type": "integer"}},
			},
			wantOneOf: []*JSONSchema{{Type: SingleType("string")}, {Type: SingleType("integer")}},
		},
		{
			name: "allOf",
			schema: map[string]any{
				"nullable": true,
				"allOf":    []any{map[string]any{"$ref": "#/components/schemas/Base"}},
			},
			wantAllOf: []*JSONSchema{{Ref: "#/$defs/Base"}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root, err := Convert(docWithSchemas("3.0.3", map[string]any{
				"A":    tt.schema,
				"Base": map[string]any{"type": "object"},
			}))
			if err != nil || root == nil || root.Defs["A"] == nil {
				t.Fatalf("missing converted A: root=%+v, err=%v", root, err)
			}
			got := root.Defs["A"]
			if got.Type != nil {
				t.Errorf("type = %v, want omitted type", got.Type.Types)
			}
			if len(got.OneOf) != len(tt.wantOneOf) || (len(got.OneOf) != 0 && !reflect.DeepEqual(got.OneOf, tt.wantOneOf)) {
				t.Errorf("oneOf = %+v, want %+v", got.OneOf, tt.wantOneOf)
			}
			if len(got.AllOf) != len(tt.wantAllOf) || (len(got.AllOf) != 0 && !reflect.DeepEqual(got.AllOf, tt.wantAllOf)) {
				t.Errorf("allOf = %+v, want %+v", got.AllOf, tt.wantAllOf)
			}
		})
	}
}

// Property 1: Type array is a duplicate-free nullable extension (conditions 3.1, 3.2).
func TestConvert_TypeArrayUnique(t *testing.T) {
	property := func(input typeSet, nullable bool) bool {
		root, err := Convert(docWithSchemas("3.1.0", map[string]any{
			"A": map[string]any{"type": input, "nullable": nullable},
		}))
		if err != nil || root == nil || root.Defs["A"] == nil || root.Defs["A"].Type == nil {
			t.Logf("missing converted type: root=%+v, err=%v", root, err)
			return false
		}
		got := root.Defs["A"].Type.Types
		seen := make(map[string]bool)
		for _, typ := range got {
			if seen[typ] {
				t.Logf("output type %v contains duplicate %q", got, typ)
				return false
			}
			seen[typ] = true
		}
		if seen["null"] != (nullable || slices.Contains(input, "null")) {
			t.Logf("unexpected null membership in output type %v", got)
			return false
		}
		for _, typ := range input {
			if !seen[typ] {
				t.Logf("output type %v is missing input type %q", got, typ)
				return false
			}
		}
		return true
	}
	if err := quick.Check(property, &quick.Config{MaxCount: 200, Rand: rand.New(rand.NewSource(1))}); err != nil {
		t.Fatal(err)
	}
}

// Property 2: Root $ref resolves to the requested definition (conditions 4.1, 4.2, 4.4).
func TestConvertSchema_RootRefResolves(t *testing.T) {
	property := func(key pointerName) bool {
		name := string(key)
		description := "requested schema: " + name
		root, err := ConvertSchema(docWithSchemas("3.0.3", map[string]any{
			name:    map[string]any{"type": "string", "description": description},
			"Other": map[string]any{"type": "string", "description": "different schema"},
		}), name)
		if err != nil || root == nil {
			t.Logf("ConvertSchema(%q) = (%+v, %v)", name, root, err)
			return false
		}
		data, err := json.Marshal(root)
		if err != nil {
			t.Logf("marshal output: %v", err)
			return false
		}
		var out any
		if err := json.Unmarshal(data, &out); err != nil {
			t.Logf("decode output: %v", err)
			return false
		}
		obj, _ := out.(map[string]any)
		defs, _ := obj["$defs"].(map[string]any)
		want, _ := defs[name].(map[string]any)
		ref, _ := obj["$ref"].(string)
		got, ok := resolvePointer(out, ref)
		if ref == "" || !ok || !reflect.DeepEqual(got, want) || want["description"] != description {
			t.Logf("$ref %q resolves to (%v, %t), want $defs[%q] = %v", ref, got, ok, name, want)
			return false
		}
		if !strings.ContainsAny(name, "/~") && ref != "#/$defs/"+name {
			t.Logf("$ref = %q, want %q for a name without escapes", ref, "#/$defs/"+name)
			return false
		}
		return true
	}
	if err := quick.Check(property, &quick.Config{MaxCount: 200, Rand: rand.New(rand.NewSource(1))}); err != nil {
		t.Fatal(err)
	}
}

// Condition: 4.3.
func TestConvertSchemaByKindSuffix_EscapesRef(t *testing.T) {
	const name = "example.com/v1.Widget"
	root, err := ConvertSchemaByKindSuffix(docWithSchemas("3.0.3", map[string]any{
		name: map[string]any{"type": "object"},
	}), "Widget")
	if err != nil || root == nil {
		t.Fatalf("ConvertSchemaByKindSuffix() = (%+v, %v)", root, err)
	}
	if want := "#/$defs/example.com~1v1.Widget"; root.Ref != want {
		t.Errorf("$ref = %q, want %q", root.Ref, want)
	}
	data, err := json.Marshal(root)
	if err != nil {
		t.Fatalf("marshal output: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("decode output: %v", err)
	}
	defs, _ := out["$defs"].(map[string]any)
	want, exists := defs[name]
	if got, ok := resolvePointer(out, root.Ref); !exists || !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("$ref %q resolves to (%v, %t), want $defs[%q] = %v", root.Ref, got, ok, name, want)
	}
}

// Conditions: 5.1, 5.2, 5.3.
func TestConvertSchemaByKindSuffix_Ambiguous(t *testing.T) {
	const (
		kind = "HorizontalPodAutoscaler"
		v1   = "io.k8s.api.autoscaling.v1." + kind
		v2   = "io.k8s.api.autoscaling.v2." + kind
	)
	for _, tt := range []struct {
		name     string
		keys     []string
		wantRef  string
		wantText []string
	}{
		{name: "two matches", keys: []string{v1, v2}, wantText: []string{v1, v2}},
		{name: "one match", keys: []string{v2, "example.Widget"}, wantRef: "#/$defs/" + v2},
		{name: "no match", keys: []string{"example.Widget"}, wantText: []string{kind}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			schemas := make(map[string]any)
			for _, name := range tt.keys {
				schemas[name] = map[string]any{"type": "object"}
			}
			root, err := ConvertSchemaByKindSuffix(docWithSchemas("3.0.3", schemas), kind)
			if len(tt.wantText) != 0 {
				if root != nil {
					t.Errorf("got schema with $ref %q, want nil schema", root.Ref)
				}
				if err == nil {
					t.Fatalf("got nil error, want an error naming %v", tt.wantText)
				}
				for _, text := range tt.wantText {
					if !strings.Contains(err.Error(), text) {
						t.Errorf("error %q does not contain %q", err, text)
					}
				}
				return
			}
			if err != nil || root == nil {
				t.Fatalf("got (%+v, %v), want a root schema without error", root, err)
			}
			if root.Ref != tt.wantRef {
				t.Errorf("$ref = %q, want %q", root.Ref, tt.wantRef)
			}
		})
	}
}

// Property 3 failure examples (conditions 6.1, 6.2, 6.3, 6.4).
func TestConvert_BuildFailureSurfaced(t *testing.T) {
	badItems := map[string]any{"type": "array", "items": "oops"}
	for _, tt := range []struct {
		name      string
		component string
		schema    map[string]any
		path      []string
	}{
		{"scalar items", "A", badItems, nil},
		{"object allOf", "A", map[string]any{"allOf": map[string]any{"type": "string"}}, nil},
		{"nested scalar items", "B", map[string]any{
			"type":       "object",
			"properties": map[string]any{"p": badItems},
		}, []string{`properties["p"]`}},
		{"items", "A", map[string]any{"items": badItems}, []string{"items"}},
		{"additionalProperties", "A", map[string]any{"additionalProperties": badItems}, []string{"additionalProperties"}},
		{"allOf", "A", map[string]any{"allOf": []any{map[string]any{"type": "string"}, badItems}}, []string{"allOf[1]"}},
		{"anyOf", "A", map[string]any{"anyOf": []any{badItems}}, []string{"anyOf[0]"}},
		{"oneOf", "A", map[string]any{"oneOf": []any{badItems}}, []string{"oneOf[0]"}},
		{"not", "A", map[string]any{"not": badItems}, []string{"not"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root, err := Convert(docWithSchemas("3.0.3", map[string]any{tt.component: tt.schema}))
			if root != nil {
				data, marshalErr := json.Marshal(root)
				t.Errorf("got schema %s (marshal error: %v), want nil schema", data, marshalErr)
			}
			if err == nil {
				t.Fatalf("got nil error, want a wrapped build error naming %q", tt.component)
			}
			for _, segment := range append([]string{"component " + strconv.Quote(tt.component)}, tt.path...) {
				if !strings.HasPrefix(err.Error(), segment+": ") {
					t.Errorf("error %q does not start with location %q", err, segment)
				}
				err = errors.Unwrap(err)
				if err == nil {
					t.Fatalf("location %q does not wrap the underlying error", segment)
				}
			}
		})
	}
}
