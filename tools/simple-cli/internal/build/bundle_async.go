package build

import (
	"context"
	"fmt"
	"os/exec"
)

// BundleAsync bundles the action for async execution using simple-sdk-build from @simpleplatform/sdk.
func BundleAsync(dir, entryPoint, outFile string) error {
	return bundleAsync(context.Background(), exec.Command, dir, entryPoint, outFile)
}

// BundleAsyncContext runs npx with the build's cancellation context.
func BundleAsyncContext(ctx context.Context, dir, entryPoint, outFile string) error {
	return bundleAsync(ctx, func(name string, args ...string) *exec.Cmd { return exec.CommandContext(ctx, name, args...) }, dir, entryPoint, outFile)
}

func bundleAsync(_ context.Context, command func(string, ...string) *exec.Cmd, dir, entryPoint, outFile string) error {
	if err := requireLocalPackage(dir, sdkPackage); err != nil {
		return err
	}
	cmd := command("npx", bundleAsyncCommandArgs(entryPoint, outFile)...)
	cmd.Dir = dir
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("simple-sdk-build failed: %s: %w", string(output), err)
	}
	return nil
}

func bundleAsyncCommandArgs(entryPoint, outFile string) []string {
	return []string{"--no", "--", "simple-sdk-build", entryPoint, outFile}
}
