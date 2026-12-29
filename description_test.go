package notify

import (
	"reflect"
	"slices"
	"sync"
	"testing"
)

// fullDescription returns a Description with every slice populated.
func fullDescription(name string) Description {
	return Description{
		Name:        name,
		DisplayName: "Full",
		Categories:  []Category{CategoryPush, CategoryChat},
		Connection:  ConnectionHTTP,
		SelfHosted:  true,
		HostCode:    "host code",
		Settings: []Setting{{
			Key:          "mode",
			Label:        "Mode",
			Type:         InputSelect,
			Required:     true,
			Secret:       true,
			Destination:  true,
			Advanced:     true,
			HostProvided: true,
			Needs:        "other",
			FormerKeys:   []FormerKey{{Key: "old_mode", Note: "differs"}},
			Help:         "help",
			Example:      "a",
			Default:      "a",
			Choices:      []Choice{{Value: "a", Label: "A"}},
		}},
		ExactlyOne: [][]string{{"x", "y"}},
	}
}

// scramble overwrites every slice element reachable from d, in place.
func scramble(d Description) {
	d.Categories[0] = "changed"
	d.Settings[0].FormerKeys[0].Key = "changed"
	d.Settings[0].Choices[0].Value = "changed"
	d.Settings[0].Key = "changed"
	d.ExactlyOne[0][0] = "changed"
	d.ExactlyOne[0] = nil
}

// sliceData collects the backing array of every slice reachable from v, by
// path, and fails on an empty one so that no field goes unchecked.
func sliceData(t *testing.T, v reflect.Value, path string, into map[string]uintptr) {
	t.Helper()
	switch v.Kind() {
	case reflect.Slice:
		if v.Len() == 0 {
			t.Fatalf("%s is empty: add it to fullDescription", path)
		}
		into[path] = v.Pointer()
		for i := range v.Len() {
			sliceData(t, v.Index(i), path+"[]", into)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			sliceData(t, v.Field(i), path+"."+v.Type().Field(i).Name, into)
		}
	case reflect.Map, reflect.Pointer, reflect.Interface:
		t.Fatalf("%s: teach the deep copy and this test about %s fields", path, v.Kind())
	}
}

func assertPanics(t *testing.T, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatal("expected a panic")
		}
	}()
	f()
}

func TestRegisterDescription_PanicsOnEmptyName(t *testing.T) {
	assertPanics(t, func() { RegisterDescription(Description{Name: "   "}) })
}

func TestRegisterDescription_PanicsOnDuplicate(t *testing.T) {
	RegisterDescription(Description{Name: "description-test-dup"})
	assertPanics(t, func() {
		RegisterDescription(Description{Name: " Description-Test-DUP "})
	})
}

func TestDescribe_NormalisesNames(t *testing.T) {
	RegisterDescription(Description{Name: " Description-Test-Case ", DisplayName: "Case"})

	d, ok := Describe("  DESCRIPTION-TEST-CASE\t")
	if !ok {
		t.Fatal("expected a description")
	}
	if d.Name != "description-test-case" {
		t.Errorf("Name = %q, want the registered form", d.Name)
	}
	if d.DisplayName != "Case" {
		t.Errorf("DisplayName = %q", d.DisplayName)
	}
}

func TestDescribe_Unknown(t *testing.T) {
	d, ok := Describe("description-test-unknown")
	if ok {
		t.Fatal("expected no description")
	}
	if !reflect.DeepEqual(d, Description{}) {
		t.Errorf("expected the zero Description, got %#v", d)
	}
}

func TestRegisterDescription_DoesNotRegisterAProvider(t *testing.T) {
	RegisterDescription(Description{Name: "description-test-only"})

	if slices.Contains(RegisteredTypes(), "description-test-only") {
		t.Error("a description must not add a provider")
	}
}

func TestDescribe_ReturnsWhatWasRegistered(t *testing.T) {
	RegisterDescription(fullDescription("description-test-roundtrip"))

	got, _ := Describe("description-test-roundtrip")
	if want := fullDescription("description-test-roundtrip"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v\nwant %#v", got, want)
	}
}

func TestRegisterDescription_CopiesItsArgument(t *testing.T) {
	d := fullDescription("description-test-copy-in")
	RegisterDescription(d)
	scramble(d)

	got, _ := Describe("description-test-copy-in")
	if want := fullDescription("description-test-copy-in"); !reflect.DeepEqual(got, want) {
		t.Errorf("stored data changed with the caller's: %#v", got)
	}
}

func TestDescribe_ReturnsACopy(t *testing.T) {
	RegisterDescription(fullDescription("description-test-copy-out"))

	first, ok := Describe("description-test-copy-out")
	if !ok {
		t.Fatal("expected a description")
	}
	scramble(first)

	got, _ := Describe("description-test-copy-out")
	if want := fullDescription("description-test-copy-out"); !reflect.DeepEqual(got, want) {
		t.Errorf("stored data changed with the returned copy: %#v", got)
	}
}

func TestDescribe_SharesNoSlice(t *testing.T) {
	RegisterDescription(fullDescription("description-test-shares"))
	a, okA := Describe("description-test-shares")
	b, okB := Describe("description-test-shares")
	if !okA || !okB {
		t.Fatal("expected a description")
	}

	aData, bData := map[string]uintptr{}, map[string]uintptr{}
	sliceData(t, reflect.ValueOf(a), "Description", aData)
	sliceData(t, reflect.ValueOf(b), "Description", bData)
	for path, ptr := range aData {
		if bData[path] == ptr {
			t.Errorf("%s is shared between two results", path)
		}
	}
}

func TestDescriptions_ConcurrentUseIsSafe(t *testing.T) {
	RegisterDescription(fullDescription("description-test-concurrent"))

	names := []string{"description-test-c0", "description-test-c1", "description-test-c2", "description-test-c3"}
	var wg sync.WaitGroup
	for _, name := range names {
		wg.Add(2)
		go func() {
			defer wg.Done()
			RegisterDescription(fullDescription(name))
		}()
		go func() {
			defer wg.Done()
			_, _ = Describe("description-test-concurrent")
		}()
	}
	wg.Wait()
}

// The values are public: hosts store and compare them.
func TestDescriptionConstants(t *testing.T) {
	got := []string{
		string(CategoryPush), string(CategoryChat), string(CategoryEmail), string(CategorySMS),
		string(CategoryDevOps), string(CategorySocial), string(CategoryMedia), string(CategoryAutomation),
		string(ConnectionHTTP), string(ConnectionHost), string(ConnectionDirect),
		string(InputString), string(InputMultiline), string(InputURL), string(InputSelect),
		string(InputList), string(InputNumber), string(InputBool), string(InputObject),
	}
	want := []string{
		"push", "chat", "email", "sms",
		"devops", "social", "media", "automation",
		"http", "host", "direct",
		"string", "multiline", "url", "select",
		"list", "number", "bool", "object",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}
