package protocol

import "strings"

// SessionWriteInput carries the explicit execution identity and exactly one
// existing typed memory mutation. The controller resolves the session within
// the same durable command; callers must not supply a stored session ID.
type SessionWriteInput struct {
	Session     SessionResolveInput     `json:"session"`
	Observation *ObservationCreateInput `json:"observation,omitempty"`
	Prompt      *PromptCreateInput      `json:"prompt,omitempty"`
	Passive     *CapturePassiveInput    `json:"passive,omitempty"`
}

func (input SessionWriteInput) Validate() error {
	if err := input.Session.Validate(); err != nil {
		return err
	}
	if countSessionWrites(input.Observation != nil, input.Prompt != nil, input.Passive != nil) != 1 {
		return &Error{Code: CodeInvalidRequest, Message: "session.write requires exactly one memory mutation"}
	}
	var project, sessionID string
	switch {
	case input.Observation != nil:
		project, sessionID = input.Observation.ProjectID, input.Observation.SessionID
	case input.Prompt != nil:
		project, sessionID = input.Prompt.ProjectID, input.Prompt.SessionID
		if strings.TrimSpace(input.Prompt.Content) == "" {
			return &Error{Code: CodeInvalidRequest, Message: "prompt content is required"}
		}
	case input.Passive != nil:
		project, sessionID = input.Passive.ProjectID, input.Passive.SessionID
		if strings.TrimSpace(input.Passive.Content) == "" {
			return &Error{Code: CodeInvalidRequest, Message: "passive capture content is required"}
		}
	}
	if sessionID != "" {
		return &Error{Code: CodeInvalidRequest, Message: "session.write does not accept a stored session_id"}
	}
	if !validResourceToken(project) {
		return &Error{Code: CodeInvalidRequest, Message: "invalid project_id"}
	}
	if project != input.Session.ProjectID {
		return &Error{Code: CodeProjectMismatch, Message: "write project does not match execution project"}
	}
	if input.Observation != nil {
		return input.Observation.Validate()
	}
	return nil
}

// SessionWriteOutput contains the result of the selected mutation, not an
// internal session ID. It uses the same result contracts as standalone writes.
type SessionWriteOutput struct {
	Observation *ObservationCreateOutput `json:"observation,omitempty"`
	Prompt      *PromptCreateOutput      `json:"prompt,omitempty"`
	Passive     *CapturePassiveOutput    `json:"passive,omitempty"`
}

// ValidateFor ensures that a response belongs to the requested mutation.
func (output SessionWriteOutput) ValidateFor(input SessionWriteInput) error {
	if countSessionWrites(output.Observation != nil, output.Prompt != nil, output.Passive != nil) != 1 ||
		(output.Observation != nil) != (input.Observation != nil) ||
		(output.Prompt != nil) != (input.Prompt != nil) ||
		(output.Passive != nil) != (input.Passive != nil) {
		return &Error{Code: CodeInternal, Message: "controller returned a different session write result"}
	}
	if output.Observation != nil {
		if output.Observation.Ref.ProjectID != input.Session.ProjectID {
			return &Error{Code: CodeInternal, Message: "controller returned an observation from another project"}
		}
		return output.Observation.Ref.Validate()
	}
	if output.Prompt != nil && !output.Prompt.Created {
		return &Error{Code: CodeInternal, Message: "controller did not confirm prompt creation"}
	}
	return nil
}

func countSessionWrites(present ...bool) int {
	count := 0
	for _, value := range present {
		if value {
			count++
		}
	}
	return count
}
