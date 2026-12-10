package instruction

import (
	"embed"
	"errors"
	"fmt"
	"strings"
)

// Unexported so that no other package can name it. An untyped string constant
// is assignable to it without being named, but a string variable, which could
// hold material read at run time, needs a conversion to it that no other
// package can write. So Of accepts constants only.
type constant string

type Text struct {
	text string
}

func Of(text constant) Text {
	return Text{text: string(text)}
}

// The compiler fills an embed.FS from files in Panel's own source tree, and
// nothing can add to one at run time, so its files are as fixed as a constant.
// Several files are joined in the order named, so the same names always give
// the same bytes.
func Embedded(files embed.FS, names ...string) (Text, error) {
	if len(names) == 0 {
		return Text{}, errors.New("instruction: no file named")
	}
	parts := make([]string, 0, len(names))
	for _, name := range names {
		content, err := files.ReadFile(name)
		if err != nil {
			return Text{}, fmt.Errorf("instruction %s: %w", name, err)
		}
		parts = append(parts, strings.TrimRight(string(content), "\n"))
	}
	return Text{text: strings.Join(parts, "\n\n")}, nil
}

func (t Text) String() string {
	return t.text
}
