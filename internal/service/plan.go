package service

import "github.com/xyzzylabs/civic-data-mcp/internal/planner"

type PlanRequest = planner.PlanRequest
type PlanResult = planner.PlanResult
type PlanSource = planner.PlanSource
type PlanIssue = planner.PlanIssue

func PlanQuery(root string, q PlanRequest) (PlanResult, error) { return planner.PlanQuery(root, q) }
