# Agent rules

Rules for any agent working in this repo.

- **Start here:** [README.md](./README.md) says what the daemon does and
  every setting; [DESIGN.md](./DESIGN.md) says how, and its
  [Build plan](./DESIGN.md#build-plan) lists the order of work. Follow them;
  if something in them is wrong or missing, fix the doc in the same pull
  request and say so.
- **Style:** Go follows
  [Google's Go style guide](https://google.github.io/styleguide/go/), shell
  follows [Google's shell style guide](https://google.github.io/styleguide/shellguide.html),
  Markdown keeps prose to 80 columns (`.markdownlint.yaml`). Code should be
  auditable against those guides.
- **Tests:** every change to behavior comes with tests, and `go test ./...`
  passes. Tests never touch real hardware, `/dev/i2c-*` or the network.
- **Tracking work:** follow
  [WORKFLOW.md](https://github.com/clevi/agent-skills/blob/main/WORKFLOW.md)
  (or `.agent-skills/WORKFLOW.md` if that checkout exists) for issues,
  branches, pull requests and hand-offs. If you can't open either, tell Cole
  before creating issues or pull requests.
- **Workflow:** one goal per pull request, against `main`. Never push to
  `main` or force-push. Cole reviews and merges.
- **Releases:** bump `VERSION` in its own pull request; merging it tags and
  publishes the release ([DESIGN.md](./DESIGN.md#code-and-releases)). Don't
  push tags.
- **Docs:** plain English a junior engineer can follow; keep the README's
  tables in step with the code.
- **Commits:** add your co-author trailer.
