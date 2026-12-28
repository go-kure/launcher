package patch

import "testing"

// A text that holds a second document means the cut was wrong, whatever line end is used.
func TestOneDocumentRefusesASecondDocument(t *testing.T) {
	ends := map[string]string{"LF": "\n"}
	for name, br := range yamlLineEnds {
		ends[name] = br
	}
	for name, br := range ends {
		t.Run(name, func(t *testing.T) {
			if err := oneDocument("a: 1" + br + "---" + br + "b: 2" + br); err == nil {
				t.Fatal("no error for two documents")
			}
			if err := oneDocument("a: 1" + br + "..." + br + "# c" + br); err != nil {
				t.Fatalf("one ended document: %v", err)
			}
		})
	}
}
