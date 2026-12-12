# Project working rules

Prefer the smallest solution: existing application features, the standard library, native platform features, and installed dependencies before new code. Do not add speculative abstractions or dependencies. Validate trust boundaries and leave one runnable check for nontrivial logic. Use `ponytail:` comments for deliberate simplifications and document their limits.

## Deployment policy

- Commit and push changes to the user's GitHub repository first.
- Wait for the Docker image publishing workflow for the intended revision to finish successfully. A queued or running workflow is not approval to deploy.
- Deploy the published GHCR image by its immutable digest (or the matching commit tag after resolving its digest). Never build application images on the production server and never deploy an unverified `latest` tag.
- Back up the existing deployment and verify the backup before switching. Preserve a rollback container and its data until the replacement passes health checks.
- This replacement is a fresh installation: preserve old data in backups but do not import it.
- Keep server addresses, SSH identity paths and deployment credentials out of tracked files. Use the user's supplied target and identity; do not probe unrelated servers.
