package core

import (
	"errors"

	"nexus/host/internal/api"
	"nexus/host/internal/attachments"
)

type attachmentArgs struct {
	AttachmentID string `json:"attachmentId"`
	Filename     string `json:"filename"`
	Text         string `json:"text"`
}

func (c *Core) sendFile(call api.Call, args attachmentArgs) (any, error) {
	sender, err := c.identity(call, "send_file")
	if err != nil {
		return nil, err
	}
	result, err := c.d.Attachments.Publish(call.Ctx, args.AttachmentID, sender.ID, sender.Name, args.Filename, args.Text)
	var invalid attachments.Invalid
	if errors.As(err, &invalid) {
		return nil, api.Errorf("%s", invalid)
	}
	return result, err
}
