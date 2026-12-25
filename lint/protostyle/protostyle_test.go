package protostyle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGoCamelCase checks acronym, digit, and leading-underscore conversions.
func TestGoCamelCase(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"space_id", "SpaceId"},
		{"session_key", "SessionKey"},
		{"http_url", "HttpUrl"},
		{"s4fs_ns", "S4FsNs"},
		{"require_s4fs", "RequireS4Fs"},
		{"pcm_s16le", "PcmS16Le"},
		{"account_sobject_bindings", "AccountSobjectBindings"},
		{"a_b_c", "ABC"},
		{"_leading", "XLeading"},
		{"v2_api", "V2Api"},
		{"state", "State"},
		{"foo_1bar", "Foo_1Bar"},
	}
	for _, tc := range cases {
		if got := goCamelCase(tc.in); got != tc.want {
			t.Errorf("goCamelCase(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestFieldCommentSpaceId verifies the exact space_id regression pattern.
func TestFieldCommentSpaceId(t *testing.T) {
	bad := `syntax = "proto3";
package s4wave.oshost;

// Config configures the Space-scoped OS services host controller.
message Config {
  // space_id is the shared object ID of the Space holding the placed os-host
  // node. Streams are admitted only for peers authorized to read space_id.
  string space_id = 1;
}
`
	findings := CheckSource("os-host.proto", []byte(bad), Options{})
	if len(findings) != 1 {
		t.Fatalf("expected 1 finding, got %d: %v", len(findings), findings)
	}
	f := findings[0]
	if f.Rule != "comment-name" || f.Line != 8 {
		t.Fatalf("unexpected finding: %s", f)
	}
	if !strings.Contains(f.Message, `"SpaceId"`) || !strings.Contains(f.Message, `"space_id"`) {
		t.Fatalf("unexpected message: %s", f.Message)
	}

	good := `syntax = "proto3";
package s4wave.oshost;

// Config configures the Space-scoped OS services host controller.
message Config {
  // SpaceId is the shared object ID of the Space holding the placed os-host
  // node. Streams are admitted only for peers authorized to read SpaceId.
  string space_id = 1;
}
`
	if got := CheckSource("os-host.proto", []byte(good), Options{}); len(got) != 0 {
		t.Fatalf("expected 0 findings, got %v", got)
	}
}

// TestDeclarationKinds checks messages, enums, values, services, RPCs, oneofs,
// maps, repeated/optional fields, nested blocks, options, and extend blocks.
func TestDeclarationKinds(t *testing.T) {
	src := `syntax = "proto3";
package example;

import "google/protobuf/descriptor.proto";

// File header separated by a blank line must not attach.

extend google.protobuf.MessageOptions {
  // id is a custom extension option and is skipped.
  string id = 51700;
}

// bad_msg fails because it does not match Message.
message GoodMsg {
  // NestedMsg is valid.
  message NestedMsg {
    // http_url fails acronym conversion.
    string http_url = 1;
  }

  // repeated_items fails snake_case.
  repeated string repeated_items = 1;
  // ItemCounts is valid for a map field.
  map<string, int32> item_counts = 2;
  // ParentId is valid for an optional field with a multiline option literal.
  optional string parent_id = 3 [(world.ref) = {
    predicate: "example/parent"
    index: true
  }];

  oneof choice {
    // raw_choice fails inside a oneof.
    string raw_choice = 4;
    // GoodChoice passes inside a oneof.
    NestedMsg good_choice = 5;
  }

  // String with braces and comment markers { } ; // /* must not break parsing.
  string note = 6 [default = "{ } ; // /*"];
}

// BadEnum does not match MyEnum.
enum MyEnum {
  // wrong_zero fails enum value name check.
  MY_ENUM_UNKNOWN = 0;
  // MY_ENUM_READY passes.
  MY_ENUM_READY = 1;
}

// WrongService does not match Echo.
service Echo {
  // wrong_rpc fails RPC name check.
  rpc Send(GoodMsg) returns (GoodMsg);
  // Receive passes.
  rpc Receive(GoodMsg) returns (stream GoodMsg);
}
`
	findings := CheckSource("example.proto", []byte(src), Options{})
	wantLines := []struct {
		line int
		want string
	}{
		{14, `"GoodMsg"`},
		{18, `"HttpUrl"`},
		{22, `"RepeatedItems"`},
		{33, `"RawChoice"`},
		{39, `"Note"`},
		{43, `"MyEnum"`},
		{45, `"MY_ENUM_UNKNOWN"`},
		{51, `"Echo"`},
		{53, `"Send"`},
	}
	if len(findings) != len(wantLines) {
		t.Fatalf("expected %d findings, got %d:\n%v", len(wantLines), len(findings), findings)
	}
	for i, w := range wantLines {
		if findings[i].Line != w.line || !strings.Contains(findings[i].Message, w.want) {
			t.Errorf("finding[%d] = %s, want line %d containing %s", i, findings[i], w.line, w.want)
		}
	}
}

// TestOptionalModes verifies RequireComments, RequirePeriod, and generated skipping.
func TestOptionalModes(t *testing.T) {
	src := `syntax = "proto3";
package example;

// Msg has no trailing period
message Msg {
  string raw_field = 1;
}
`
	if got := CheckSource("a.proto", []byte(src), Options{}); len(got) != 0 {
		t.Fatalf("default mode should pass, got %v", got)
	}
	got := CheckSource("a.proto", []byte(src), Options{RequireComments: true, RequirePeriod: true})
	if len(got) != 2 {
		t.Fatalf("expected 2 findings in strict mode, got %d: %v", len(got), got)
	}
	if got[0].Rule != "comment-period" || got[1].Rule != "missing-comment" {
		t.Fatalf("unexpected rules: %v", got)
	}

	gen := "// Code generated by tool. DO NOT EDIT.\n" + src
	if got := CheckSource("gen.proto", []byte(gen), Options{RequireComments: true, RequirePeriod: true}); len(got) != 0 {
		t.Fatalf("generated file should be skipped, got %v", got)
	}
}

// TestCheckPathsSkipsIgnoredDirs confirms vendor and node_modules are skipped.
func TestCheckPathsSkipsIgnoredDirs(t *testing.T) {
	dir := t.TempDir()
	mustWrite := func(rel, content string) {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bad := "syntax = \"proto3\";\nmessage A {\n  // foo_bar bad.\n  string foo_bar = 1;\n}\n"
	mustWrite("pkg/a.proto", bad)
	mustWrite("vendor/v/b.proto", bad)
	mustWrite("node_modules/n/c.proto", bad)

	findings, err := CheckPaths([]string{dir}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 1 || filepath.Base(findings[0].File) != "a.proto" {
		t.Fatalf("expected only pkg/a.proto finding, got %v", findings)
	}
}
