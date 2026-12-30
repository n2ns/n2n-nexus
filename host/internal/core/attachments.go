package core

import "nexus/host/internal/api"

type attachmentArgs struct {
	AttachmentID string `json:"attachmentId"`
	Filename     string `json:"filename"`
	Text         string `json:"text"`
}

func (c *Core) sendFile(srv *api.Server) api.ToolFunc {
	return api.Tool(attachmentArgs{}, func(call api.Call, args attachmentArgs) (any, error) {
		sender, err := c.identity(call, "send_file")
		if err != nil {
			return nil, err
		}
		return srv.PublishAttachment(call.Ctx, sender, args.AttachmentID, args.Filename, args.Text)
	})
}
