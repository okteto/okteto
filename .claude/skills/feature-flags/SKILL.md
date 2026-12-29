---
name: feature-flags
description: Conventions for OKTETO_* environment variables that switch behavior in the CLI - reading them, choosing the default, promoting an alpha flag and renaming a variable without breaking users. Use when adding, promoting, renaming or removing one.
---

# Feature flags

## Add a flag

- Name the variable `OKTETO_<FEATURE>` and the constant `Okteto<Feature>EnvVar`. Declare it in the package that owns the feature, not in a shared list.
- Read it once, where the implementation is chosen, and return a strategy. The rest of the code never checks the flag:

  ```go
  func newUploader() uploader {
      if env.LoadBoolean(OktetoFastUploadEnvVar) {
          return fastUploader{}
      }
      return defaultUploader{}
  }
  ```

- If today's behavior is to do nothing, the default strategy is a no-op (see `pkg/divert/noop`). If the flag has a single call site, a plain `if` is enough.
- Test each path on its own.

## Choose the default

An unset flag keeps today's behavior. Change the default only when the new path is proven in production, and write the reason next to the constant. `OktetoBuildQueueEnabledEnvVar` in `pkg/cmd/build/build.go` started as `false` and is now `true`.

Read it with the helpers in `pkg/env`: `LoadBoolean` (unset is `false`), `LoadBooleanOrDefault`, `LoadIntOrDefault` and `LoadTimeOrDefault`. With an invalid value, the two boolean helpers print a warning and return `false`, even when the default is `true`.

Once the new path is the only one in use, delete the flag and the old code.

## Rename a variable

Promoting `OKTETO_ALPHA_X` to `OKTETO_X` is a rename too. Keep the old name working:

1. The new name wins when it isn't empty. Otherwise use the old one, and then the default. An empty new name doesn't hide the old one.
2. Mark the old constant with a `Deprecated:` paragraph.
3. Log only when the old name is the one in use:
   - `Warning` when only the user can set it. Example: `GetCliImage` in `pkg/config/image.go`.
   - `Logger().Debugf` when the Okteto platform can send it, because the user can't fix that. Example: `getCompressionEnv` in `pkg/build/buildkit/opt.go`.

Do the fallback where the value is read, and nowhere else. A platform variable is exported only if the same name isn't set locally, so to override it the user sets the new name. Don't add code to the context or the manifest executor to cover that case.
