---
title: "GitLab: test Collector configs on merge requests"
description: "The otelsight GitLab CI include tests OpenTelemetry Collector config changes on every merge request and keeps one note with the diff, tests and cost."
---
# GitLab

otelsight runs on GitLab merge requests like on GitHub pull requests: the diff against the target
branch, your test files and the PII scan, in one merge request note that is updated on every push.
The note is the same Markdown as the GitHub comment, and the job fails when a `--fail-on` rule
triggers or a test fails.

## Set it up

1. Create a project access token (Settings, Access tokens) with the `api` scope and the Reporter
   role, and add it as a masked CI/CD variable named `GITLAB_TOKEN`. `CI_JOB_TOKEN` cannot write
   notes.
2. Include the template in `.gitlab-ci.yml`:

    ```yaml title=".gitlab-ci.yml"
    --8<-- "examples/workflows/.gitlab-ci.yml"
    ```

3. Put the config, fixtures, prices and rules in a [settings file](settings.md) at the repository
   root, the same one `otelsight` reads on your laptop:

    ```yaml title="otelsight.settings.yaml"
    --8<-- "examples/workflows/otelsight.settings.yaml"
    ```

The job runs on `merge_request_event` pipelines, fetches the whole history (`GIT_DEPTH: 0`, for
`git show` of the base config) and diffs against `$CI_MERGE_REQUEST_DIFF_BASE_SHA`, or in a
merged-results pipeline against `$CI_MERGE_REQUEST_TARGET_BRANCH_SHA`, the target's tip the MR was
merged into. The report is
also kept as a job artifact (`otelsight-report.md`), whole even when the note is cut to GitLab's
limit of 1,000,000 characters.

## Inputs

| Input | Default | What it does |
|---|---|---|
| `version` | the template's release | otelsight release to download |
| `stage` | `test` | stage of the job |
| `settings` | `otelsight.settings.yaml`, found by otelsight | another settings file |
| `config`, `fixtures`, `fail-on` | from the settings file | the same as the `diff` flags; `config` also takes several, one per line, or a glob (one note, a section each) |
| `test-files` | none | test files to run, one per line |
| `behavior` | `update` | `update` (one note, edited), `new` (a note per push), `delete-and-new` |
| `comment` | `true` | `false` keeps the report as an artifact only |
| `summary` | `false` | a plain words summary of the diff written by Claude, from a masked `ANTHROPIC_API_KEY` CI/CD variable; see [AI summary](action.md#ai-summary) |
| `summary-model` | the newest the key can use | the Claude model for the summary |

The job uses `alpine`, downloads the release archive and checks it against the release's
`checksums.txt` before running it. An image that already has `otelsight` on `PATH` (and `git`)
skips the download: set `image:` on the `otelsight` job.

## Self-managed GitLab

Nothing to change: the template reads `$CI_API_V4_URL`. If the runners cannot reach GitHub,
mirror the release archive and its `checksums.txt` and set the `OTELSIGHT_DOWNLOAD_URL` variable to
the mirror (the part before `/v<version>/`).

## Without the template

The template is two commands, which any CI can run:

```sh
otelsight report --base "$CI_MERGE_REQUEST_DIFF_BASE_SHA" --test-file otel/otelsight.yaml -o otelsight-report.md
otelsight comment gitlab --path otelsight-report.md
```

`otelsight comment gitlab` reads `GITLAB_TOKEN`, `CI_PROJECT_ID`, `CI_MERGE_REQUEST_IID` and
`CI_API_V4_URL`; outside GitLab CI pass `--project`, `--merge-request` and `--api-url`.
`otelsight comment github` does the same for a pull request, and is what the
[GitHub Action](action.md) runs.

## What differs from GitHub

- GitLab cannot hide a note, so there is no `hide-and-new`.
- Fork merge requests run in the fork's project by default, without the parent's variables: the
  job then has no `GITLAB_TOKEN`, skips the note and keeps the report in the artifact. In the
  project itself, a missing `GITLAB_TOKEN` fails the job.
