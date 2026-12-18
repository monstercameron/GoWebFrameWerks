package shared

import "github.com/monstercameron/GoWebFrameWerks/rpc"

// RPC is the shared zero-codegen procedure registry for example 11.
var RPC = rpc.NewRegistry()

// ListTasks loads tasks from the persistent store (supports GET and POST).
var ListTasks = rpc.Query[ListTasksRequest, ListTasksResponse](RPC, "tasks.list", rpc.AllowGET())

// CreateTask validates and persists a new task.
var CreateTask = rpc.Action[CreateTaskInput, CreateTaskResponse](RPC, "tasks.create")

// UpdateTask validates and updates an existing task.
var UpdateTask = rpc.Action[UpdateTaskInput, UpdateTaskResponse](RPC, "tasks.update")

// DeleteTask removes a task by ID.
var DeleteTask = rpc.Action[DeleteTaskRequest, DeleteTaskResponse](RPC, "tasks.delete")

// Login authenticates a user and issues an HMAC-SHA256 signed session cookie.
var Login = rpc.Action[LoginInput, LoginResponse](RPC, "auth.login")

// Logout clears the active session cookie.
var Logout = rpc.Action[LogoutRequest, LogoutResponse](RPC, "auth.logout")

// CurrentUser inspects the active session cookie and returns the signed-in user.
var CurrentUser = rpc.Query[CurrentUserRequest, CurrentUserResponse](RPC, "auth.me", rpc.AllowGET())
