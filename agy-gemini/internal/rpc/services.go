package rpc

import (
	"context"

	"agy-gemini/internal/proto"
)

// --- assistant.mobile.robin.notify.GeminiNotifyService ---

func (c *Client) RegisterDevice(ctx context.Context, req *proto.RegisterDeviceRequest) (*proto.RegisterDeviceResponse, error) {
	resp := &proto.RegisterDeviceResponse{}
	if err := c.Unary(ctx, GeminiNotifyServicePrefix+"RegisterDevice", req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) ListDevices(ctx context.Context, req *proto.ListDevicesRequest) (*proto.ListDevicesResponse, error) {
	resp := &proto.ListDevicesResponse{}
	if err := c.Unary(ctx, GeminiNotifyServicePrefix+"ListDevices", req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) ExecuteRemoteTools(ctx context.Context) (*Stream[*proto.ExecuteRemoteToolsRequest, *proto.ExecuteRemoteToolsResponse], error) {
	return OpenStream[*proto.ExecuteRemoteToolsRequest, *proto.ExecuteRemoteToolsResponse](
		ctx,
		c,
		GeminiNotifyServicePrefix+"ExecuteRemoteTools",
		func() *proto.ExecuteRemoteToolsResponse { return &proto.ExecuteRemoteToolsResponse{} },
	)
}

// --- assistant.mobile.robin.RobinService ---

func (c *Client) ProcessQuery(ctx context.Context) (*Stream[*proto.ProcessQueryRequest, *proto.ProcessQueryResponse], error) {
	return OpenStream[*proto.ProcessQueryRequest, *proto.ProcessQueryResponse](
		ctx,
		c,
		RobinServicePrefix+"ProcessQuery",
		func() *proto.ProcessQueryResponse { return &proto.ProcessQueryResponse{} },
	)
}

func (c *Client) ProcessSession(ctx context.Context) (*Stream[*proto.ProcessSessionRequest, *proto.ProcessSessionResponse], error) {
	return OpenStream[*proto.ProcessSessionRequest, *proto.ProcessSessionResponse](
		ctx,
		c,
		RobinServicePrefix+"ProcessSession",
		func() *proto.ProcessSessionResponse { return &proto.ProcessSessionResponse{} },
	)
}

func (c *Client) ListVegaTasks(ctx context.Context, req *proto.ListVegaTasksRequest) (*proto.ListVegaTasksResponse, error) {
	resp := &proto.ListVegaTasksResponse{}
	if err := c.Unary(ctx, RobinServicePrefix+"ListVegaTasks", req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) GetVegaTask(ctx context.Context, req *proto.GetVegaTaskRequest) (*proto.GetVegaTaskResponse, error) {
	resp := &proto.GetVegaTaskResponse{}
	if err := c.Unary(ctx, RobinServicePrefix+"GetVegaTask", req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) ListVegaTaskRuns(ctx context.Context, req *proto.ListVegaTaskRunsRequest) (*proto.ListVegaTaskRunsResponse, error) {
	resp := &proto.ListVegaTaskRunsResponse{}
	if err := c.Unary(ctx, RobinServicePrefix+"ListVegaTaskRuns", req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) GetVegaTaskRun(ctx context.Context, req *proto.GetVegaTaskRunRequest) (*proto.GetVegaTaskRunResponse, error) {
	resp := &proto.GetVegaTaskRunResponse{}
	if err := c.Unary(ctx, RobinServicePrefix+"GetVegaTaskRun", req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) ApplyVegaTaskAction(ctx context.Context, req *proto.ApplyVegaTaskActionRequest) (*proto.ApplyVegaTaskActionResponse, error) {
	resp := &proto.ApplyVegaTaskActionResponse{}
	if err := c.Unary(ctx, RobinServicePrefix+"ApplyVegaTaskAction", req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) PauseTask(ctx context.Context, req *proto.PauseTaskRequest) (*proto.PauseTaskResponse, error) {
	resp := &proto.PauseTaskResponse{}
	if err := c.Unary(ctx, RobinServicePrefix+"PauseTask", req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) ResumeTask(ctx context.Context, req *proto.ResumeTaskRequest) (*proto.ResumeTaskResponse, error) {
	resp := &proto.ResumeTaskResponse{}
	if err := c.Unary(ctx, RobinServicePrefix+"ResumeTask", req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) StopInProgressWork(ctx context.Context, req *proto.StopInProgressWorkRequest) (*proto.StopInProgressWorkResponse, error) {
	resp := &proto.StopInProgressWorkResponse{}
	if err := c.Unary(ctx, RobinServicePrefix+"StopInProgressWork", req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) CreateRemySchedule(ctx context.Context, req *proto.CreateRemyScheduleRequest) (*proto.CreateRemyScheduleResponse, error) {
	resp := &proto.CreateRemyScheduleResponse{}
	if err := c.Unary(ctx, RobinServicePrefix+"CreateRemySchedule", req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) ListRemySchedules(ctx context.Context, req *proto.ListRemySchedulesRequest) (*proto.ListRemySchedulesResponse, error) {
	resp := &proto.ListRemySchedulesResponse{}
	if err := c.Unary(ctx, RobinServicePrefix+"ListRemySchedules", req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) ExecuteRemySchedule(ctx context.Context, req *proto.ExecuteRemyScheduleRequest) (*proto.ExecuteRemyScheduleResponse, error) {
	resp := &proto.ExecuteRemyScheduleResponse{}
	if err := c.Unary(ctx, RobinServicePrefix+"ExecuteRemySchedule", req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) ListRemyGoals(ctx context.Context, req *proto.ListRemyGoalsRequest) (*proto.ListRemyGoalsResponse, error) {
	resp := &proto.ListRemyGoalsResponse{}
	if err := c.Unary(ctx, RobinServicePrefix+"ListRemyGoals", req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) ListSkills(ctx context.Context, req *proto.ListSkillsRequest) (*proto.ListSkillsResponse, error) {
	resp := &proto.ListSkillsResponse{}
	if err := c.Unary(ctx, RobinServicePrefix+"ListSkills", req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) ListCustomMcpServers(ctx context.Context, req *proto.ListCustomMcpServersRequest) (*proto.ListCustomMcpServersResponse, error) {
	resp := &proto.ListCustomMcpServersResponse{}
	if err := c.Unary(ctx, RobinServicePrefix+"ListCustomMcpServers", req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) CreateCustomMcpServer(ctx context.Context, req *proto.CreateCustomMcpServerRequest) (*proto.CreateCustomMcpServerResponse, error) {
	resp := &proto.CreateCustomMcpServerResponse{}
	if err := c.Unary(ctx, RobinServicePrefix+"CreateCustomMcpServer", req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) ReportClientPresence(ctx context.Context, req *proto.ReportClientPresenceRequest) (*proto.ReportClientPresenceResponse, error) {
	resp := &proto.ReportClientPresenceResponse{}
	if err := c.Unary(ctx, RobinServicePrefix+"ReportClientPresence", req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}
