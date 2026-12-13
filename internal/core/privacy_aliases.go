package core

import (
	"context"

	"wingsh/internal/redact"
)

type privacyAliasKey struct{}
type privacyAliasUses map[*redact.Mapper]*redact.AliasUse

// A response owns its aliases through final projection and evidence commit.
// Direct desktop/core callers get the same scope without staging RPC telemetry.
func privacyAliasContext(ctx context.Context) (context.Context, func()) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Value(privacyAliasKey{}).(privacyAliasUses); ok {
		return ctx, func() {}
	}
	uses := privacyAliasUses{}
	return context.WithValue(ctx, privacyAliasKey{}, uses), func() {
		for _, use := range uses {
			use.Close()
		}
	}
}

func privacyAliasEngine(ctx context.Context, engine *redact.Engine) *redact.Engine {
	if engine.Map == nil {
		return engine
	}
	uses, ok := ctx.Value(privacyAliasKey{}).(privacyAliasUses)
	if !ok {
		return engine
	}
	use := uses[engine.Map]
	if use == nil {
		use = engine.Map.BeginUse()
		uses[engine.Map] = use
	}
	return engine.WithAliasUse(use)
}

func (c *Core) requestPrivacy(ctx context.Context, host string) privacyState {
	state := c.snapshotPrivacy(host)
	state.engine = privacyAliasEngine(ctx, state.engine)
	return state
}
