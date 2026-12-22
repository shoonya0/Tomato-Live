package orders

import (
	"bytes"
	"encoding/json"

	"github.com/gin-gonic/gin/binding"
)

// bindJSON decodes raw and runs the same `binding:` validation gin uses.
func bindJSON(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(v); err != nil {
		return err
	}
	return binding.Validator.ValidateStruct(v)
}
