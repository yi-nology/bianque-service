package bianque

import (
	"context"

	credential "git.enjoye.top/enjoydream/bianque/biz/model/credential"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
)

// credential_types 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type credential_typesHandlers struct{}

func (credential_typesHandlers) ListCredentialTypes(ctx context.Context, c *app.RequestContext) {
	resp := &credential.ListCredentialTypesView{Types: []*credential.CredentialTypeView{}}
	for _, t := range deps.Credentials.Types(ctx) {
		flds := make([]*credential.FieldDefView, 0, len(t.Fields))
		for _, f := range t.Fields {
			flds = append(flds, &credential.FieldDefView{
				Name: f.Name, Title: f.Title, Kind: f.Kind, Required: f.Required,
				DefaultVal: f.Default, Options: f.Options, Placeholder: f.Placeholder,
				Help: f.Help, RefType: f.RefType, Mask: f.Mask,
			})
		}
		resp.Types = append(resp.Types, &credential.CredentialTypeView{
			Name: t.Name, Title: t.Title, Maturity: t.Maturity, Fields: flds, Testable: t.Testable,
			Category: t.Category,
		})
	}
	mw.SuccessResp(c, resp)
}
