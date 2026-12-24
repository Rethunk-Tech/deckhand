package gomgr

import "context"

var (
	Lower       = lower
	InstallArgs = installArgs
)

func GoEnv(ctx context.Context, key string) string { return new(Manager).goEnv(ctx, key) }

func Private(ctx context.Context, mod string) bool { return new(Manager).private(ctx, mod) }
