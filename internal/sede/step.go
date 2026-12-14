package sede

import "errors"

// Steps of a request. Nothing is signed before StepAnswer; from there on
// the AEAT has the request.
const (
	StepForm    = "form"    // the form of the type
	StepReview  = "review"  // the answer to validar
	StepAnswer  = "answer"  // the answer to the firma
	StepStatus  = "status"  // the status query
	StepCollect = "collect" // the PDF
)

// stepError is an error of one step of the flow.
type stepError struct {
	step string
	err  error
}

func (e *stepError) Error() string { return e.err.Error() }
func (e *stepError) Unwrap() error { return e.err }

// at names the step of err; nil stays nil.
func at(step string, err error) error {
	if err == nil {
		return nil
	}
	return &stepError{step, err}
}

// StepOf returns the step of an error of Request or Collect, or "".
func StepOf(err error) string {
	var e *stepError
	if errors.As(err, &e) {
		return e.step
	}
	return ""
}
