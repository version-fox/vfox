// Copyright 2027 Han Li and contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//   http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package luai

import (
	"errors"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// RefusalError is a hook's answer to the user, not a bug in the plugin: the
// hook raised a table with a string `message`. Only the message is shown.
type RefusalError struct {
	Message   string
	Traceback string // where the hook raised it, for --debug
}

func (e *RefusalError) Error() string { return e.Message }

// asRefusal turns the error of a protected call into a RefusalError if the
// function raised a table with a string `message`, and returns any other error
// as it is. A blank message says nothing, so it is not a refusal either. Other
// fields of the table are ignored.
func asRefusal(err error) error {
	var apiErr *lua.ApiError
	if !errors.As(err, &apiErr) {
		return err
	}
	raised, ok := apiErr.Object.(*lua.LTable)
	if !ok {
		return err
	}
	message, ok := raised.RawGetString("message").(lua.LString)
	if !ok || strings.TrimSpace(string(message)) == "" {
		return err
	}
	return &RefusalError{Message: string(message), Traceback: apiErr.StackTrace}
}
