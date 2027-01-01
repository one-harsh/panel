# Managing Panel

Whoever runs Panel is its **operator**. The operator chooses the model and the budget, holds the keys, and decides whether Panel approves or blocks changes. Decide who that is before you set Panel up.

| | [One repository](#one-repository) | [Several repositories, one team](#several-repositories-one-team) |
|---|---|---|
| **The settings** | In the repository | In one place, shared by all of them |
| **The keys** | The repository's secrets | The organization's or group's secrets |
| **Who controls Panel** | Whoever can merge to the default branch | Whoever can merge to the shared repository's |
| **To change the model or upgrade** | One pull request there | One pull request, for all of them |

## What goes where

- **The [settings](settings.md) say how Panel runs:** the model, the budget, the code host, and whether Panel acts on its verdict.
- **[`.panel.yaml`](repository.md) says what is true of one repository's files:** which to leave out, which are risky, and which must never be skipped.
- **[`REVIEW.md`](repository.md#guidance-in-reviewmd) tells reviewers what matters there,** in prose.

Rules for files can go in the settings too, and Panel combines both. Keep a rule about one repository in its `.panel.yaml`, so its own team can change it, and do not repeat it in the settings.

A pull request cannot change how it is reviewed. The jobs below read the settings from the default branch, and Panel reads the repository's rules from the target branch.

## One repository

Follow [GitHub](github.md) or [GitLab](gitlab.md). Everything is in the repository:

| What | On GitHub | On GitLab |
|---|---|---|
| The job, and the Panel release it downloads | `.github/workflows/` | `.gitlab-ci.yml` |
| The settings | `.github/panel.yaml` | `.gitlab/panel.yaml` |
| The keys | Repository secrets | Protected CI/CD variables |

Panel marks a pull request that edits the settings as needing a person. To have a chosen few approve those, name them for these files in `CODEOWNERS` and require their review.

## Several repositories, one team

Keep one shared repository, such as `acme/panel-manager`, that only the people who manage Panel can merge to. It holds the job, the settings and the Panel release to download. The others hold only what starts a review, and their own `.panel.yaml`.

One settings file covers them all, and on GitHub can let Panel act in some and only comment in the rest:

```yaml
repositories:
  acme/shop: {acting: on}
  acme/billing: {acting: on}
guests:
  acting: off
```

**This list does not decide which repositories are reviewed.** A repository is reviewed once Panel's account can reach it, and it has the keys and what starts a review.

### On GitHub

1. **Create the App in the organization,** and [install it](github.md#set-it-up) on each repository.
2. **Create the shared repository.** It holds no secrets. If any of the repositories is public, make this one public too, since a public repository cannot call a workflow in a private one. If you keep it private, let the others use its workflows, under **Settings → Actions → General → Access**.
3. **Add the shared workflow,** as `.github/workflows/panel-review.yml`. Start from [the one for a single repository](github.md#run-it-in-github-actions), which downloads Panel, and change two things:

   - Replace its `on:` block, since the other repositories start it:

     ```yaml
     on:
       workflow_call:
         secrets:
           PANEL_APP_KEY: {required: true}
           REVIEW_API_KEY: {required: true}
     ```

   - Write the settings from the workflow itself, since the shared repository itself is not checked out. Add this step after the download in both jobs, and pass the file to `--settings`:

     ```yaml
     - name: Write the settings
       run: |
         cat > /home/runner/panel/panel.yaml <<'EOF'
         # The settings go here.
         EOF
     ```

4. **Add the two keys as organization secrets,** limited to the repositories Panel reviews. On GitHub's Free plan, private repositories do not get organization secrets, so add the keys to each of those.
5. **Add a workflow to each repository** that calls the shared one, and [allow its events](github.md#run-it-in-github-actions):

   ```yaml
   name: panel review
   on:
     pull_request_target:
       types: [opened, synchronize, reopened, ready_for_review]
     issue_comment:
       types: [created]
   permissions:
     contents: read
   jobs:
     review:
       uses: acme/panel-manager/.github/workflows/panel-review.yml@main
       secrets:
         PANEL_APP_KEY: ${{ secrets.PANEL_APP_KEY }}
         REVIEW_API_KEY: ${{ secrets.REVIEW_API_KEY }}
   ```

**Anyone who can push to one of these repositories can read the keys,** because GitHub gives a repository's secrets to any workflow in it. The App's key works in every repository the App is installed on. Share the keys only where you trust everyone who can push.

### On GitLab

1. **Give Panel's account the Reporter role on the group,** or Developer if Panel is to approve, request changes or block there, and create its [access token](gitlab.md#set-it-up).
2. **Put [the job](gitlab.md#run-it-in-gitlab-ci) in the shared project,** as `panel-review.yml`. As on GitHub, write the settings from the job itself, before the review, and pass that file to `--settings`:

   ```yaml
   - |
     cat > /panel/panel.yaml <<'EOF'
     # The settings go here.
     EOF
   ```

3. **Add the two keys as CI/CD variables of the group,** set up as [for one project](gitlab.md#run-it-in-gitlab-ci).
4. **Include the job in each project,** on its default branch:

   ```yaml
   include:
     - project: acme/panel-manager
       ref: main
       file: panel-review.yml
   ```

5. **In each project,** keep the default branch protected, forbid pipeline variables, and add the trigger token and the webhook, as [for one project](gitlab.md#run-it-in-gitlab-ci). The member the job runs as must be able to read the shared project.

**Every project in the group and its subgroups gets the keys,** including projects Panel does not review. Anyone who can push to a protected branch in any of them can read both. Panel's account can also read all of those projects. If that is too wide, add the variables and the role to each project instead.

## Day to day

| To | With one repository | With several |
|---|---|---|
| Change the model, the budget or a shared rule | Edit the settings | Edit the settings, once |
| Upgrade Panel | Change the release the job downloads and its checksum, and any setting that release renames, in the same pull request | The same, once |
| Let Panel approve and block | Turn on [`acting`](settings.md#acting-on-the-verdict) | List the repository with `acting: on` |
| Leave files out, or mark some as risky | Edit `.panel.yaml` | Edit that repository's `.panel.yaml` |
| Add a repository | | Give Panel's account and the keys access to it, then add what starts a review |
| Remove a repository | Remove the job, the keys and Panel's access | The same, for that repository |
| Replace a key | Replace the secret, then revoke the old key | The same, once |
