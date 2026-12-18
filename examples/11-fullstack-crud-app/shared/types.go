// Package shared defines the domain models, validation schemas, and typed RPC
// contracts shared between the WebAssembly client and native Go server.
package shared

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/validate"
)

// Task status constants.
const (
	StatusOpen = "open"
	StatusDone = "done"
)

// Task priority constants.
const (
	PriorityLow    = "low"
	PriorityMedium = "medium"
	PriorityHigh   = "high"
)

// Task represents a persisted work item in the shared dashboard.
// All fields are comparable so Task works directly with rx.NewKeyedList.
type Task struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Priority  string `json:"priority"`
	Assignee  string `json:"assignee"`
	UpdatedAt string `json:"updatedAt"`
}

// User represents an authenticated workspace member.
type User struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
}

// CreateTaskInput carries validated fields for creating a new Task.
type CreateTaskInput struct {
	Title    string `json:"title"`
	Priority string `json:"priority"`
	Assignee string `json:"assignee"`
}

// UpdateTaskInput carries fields for updating an existing Task.
type UpdateTaskInput struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Priority string `json:"priority"`
	Assignee string `json:"assignee"`
}

// DeleteTaskRequest identifies a Task to delete.
type DeleteTaskRequest struct {
	ID string `json:"id"`
}

// DeleteTaskResponse confirms deletion of a Task.
type DeleteTaskResponse struct {
	DeletedID string `json:"deletedId"`
}

// ListTasksRequest optionally filters tasks by status ("", "open", "done").
type ListTasksRequest struct {
	Status string `json:"status,omitempty"`
}

// ListTasksResponse returns the matching tasks.
type ListTasksResponse struct {
	Tasks []Task `json:"tasks"`
}

// CreateTaskResponse returns the newly created task.
type CreateTaskResponse struct {
	Task Task `json:"task"`
}

// UpdateTaskResponse returns the updated task.
type UpdateTaskResponse struct {
	Task Task `json:"task"`
}

// LoginInput carries credentials submitted to the Login RPC action.
type LoginInput struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// LoginResponse returns the authenticated User on successful sign-in.
type LoginResponse struct {
	User User `json:"user"`
}

// LogoutRequest is the empty payload for Logout.
type LogoutRequest struct{}

// LogoutResponse confirms that the session cookie was cleared.
type LogoutResponse struct {
	OK bool `json:"ok"`
}

// CurrentUserRequest is the empty payload for CurrentUser.
type CurrentUserRequest struct{}

// CurrentUserResponse reports the active session status and user.
type CurrentUserResponse struct {
	Authenticated bool  `json:"authenticated"`
	User          *User `json:"user,omitempty"`
}

// IsValidPriority reports whether p is one of low, medium, or high.
func IsValidPriority(p string) bool {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case PriorityLow, PriorityMedium, PriorityHigh:
		return true
	default:
		return false
	}
}

// IsValidStatus reports whether s is one of open or done.
func IsValidStatus(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case StatusOpen, StatusDone:
		return true
	default:
		return false
	}
}

// CreateTaskSchema validates CreateTaskInput identically on both client and server.
var CreateTaskSchema = validate.NewSchema[CreateTaskInput](
	validate.Field("title", func(in CreateTaskInput) string { return in.Title },
		validate.Required("title is required"),
		validate.MinLen(3, "title must be at least 3 characters"),
		validate.MaxLen(120, "title must be at most 120 characters"),
	),
	validate.Field("priority", func(in CreateTaskInput) string { return in.Priority },
		validate.Required("priority is required"),
		validate.Custom(func(p string) string {
			if !IsValidPriority(p) {
				return "priority must be low, medium, or high"
			}
			return ""
		}),
	),
	validate.Field("assignee", func(in CreateTaskInput) string { return in.Assignee },
		validate.Required("assignee is required"),
		validate.MinLen(2, "assignee must be at least 2 characters"),
		validate.MaxLen(60, "assignee must be at most 60 characters"),
	),
)

// UpdateTaskSchema validates UpdateTaskInput on the server.
var UpdateTaskSchema = validate.NewSchema[UpdateTaskInput](
	validate.Field("id", func(in UpdateTaskInput) string { return in.ID },
		validate.Required("task id is required"),
	),
	validate.Field("title", func(in UpdateTaskInput) string { return in.Title },
		validate.Required("title is required"),
		validate.MinLen(3, "title must be at least 3 characters"),
		validate.MaxLen(120, "title must be at most 120 characters"),
	),
	validate.Field("status", func(in UpdateTaskInput) string { return in.Status },
		validate.Required("status is required"),
		validate.Custom(func(s string) string {
			if !IsValidStatus(s) {
				return "status must be open or done"
			}
			return ""
		}),
	),
	validate.Field("priority", func(in UpdateTaskInput) string { return in.Priority },
		validate.Required("priority is required"),
		validate.Custom(func(p string) string {
			if !IsValidPriority(p) {
				return "priority must be low, medium, or high"
			}
			return ""
		}),
	),
	validate.Field("assignee", func(in UpdateTaskInput) string { return in.Assignee },
		validate.Required("assignee is required"),
		validate.MinLen(2, "assignee must be at least 2 characters"),
	),
)

// LoginSchema validates LoginInput identically on both client and server.
var LoginSchema = validate.NewSchema[LoginInput](
	validate.Field("username", func(in LoginInput) string { return in.Username },
		validate.Required("username is required"),
		validate.MinLen(2, "username must be at least 2 characters"),
	),
	validate.Field("password", func(in LoginInput) string { return in.Password },
		validate.Required("password is required"),
		validate.MinLen(6, "password must be at least 6 characters"),
	),
)
