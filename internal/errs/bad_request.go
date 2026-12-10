package errs

import "fmt"

type BadRequestErr struct {
	ID         string
	Resource   string
	StatusCode int
	Message    string
}

func (e BadRequestErr) Error() string {
	return fmt.Sprintf("%s (%s) bad request. Status code: %d, %s", e.Resource, e.ID, e.StatusCode, e.Message)
}
