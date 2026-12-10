# GitHub Repository Initialization & Initial Commit Guide

This guide provides the exact commands to initialize, commit, and push the three independent Tevvit Git repositories (`tevvit-backend`, `tevvit-web`, and `tevvit-mobile`) from the local `/Users/nadeerep/my_projects/tevvit` workspace.

> **Important**:
> - Do **not** run `git init` in the parent `tevvit/` directory (it is a shared local Antigravity workspace, not a 4th Git repository).
> - Do **not** append `echo "# tevvit-..." >> README.md` — each repository already has a complete `README.md` and initialized project files.
> - All commit messages follow Tevvit's **Conventional Commits** standard (`docs/engineering/GIT_WORKFLOW.md`).

---

## 1. `tevvit-backend` (Go Backend, Migrations, OpenAPI v1, Production Deploy & Canonical Docs)

**Remote**: `https://github.com/nadeerep07/tevvit-backend.git`

```bash
cd /Users/nadeerep/my_projects/tevvit/tevvit-backend
git init
git branch -M main
git add .
git commit -m "chore(backend): initialize Go modular monolith, Postgres migrations, OpenAPI v1, deploy orchestration, and canonical docs"
git remote add origin https://github.com/nadeerep07/tevvit-backend.git
git push -u origin main
```

---

## 2. `tevvit-web` (pnpm + Turborepo: Shop Web PWA, Owner Admin, Super Admin & 7 Shared Packages)

**Remote**: `https://github.com/nadeerep07/tevvit-web.git`

```bash
cd /Users/nadeerep/my_projects/tevvit/tevvit-web
git init
git branch -M main
git add .
git commit -m "chore(web): initialize pnpm Turborepo workspace with shop-web PWA, owner-admin, super-admin, and shared packages"
git remote add origin https://github.com/nadeerep07/tevvit-web.git
git push -u origin main
```

---

## 3. `tevvit-mobile` (Flutter Android & iOS Application)

**Remote**: `https://github.com/nadeerep07/tevvit-mobile.git`

```bash
cd /Users/nadeerep/my_projects/tevvit/tevvit-mobile
git init
git branch -M main
git add .
git commit -m "chore(mobile): initialize Flutter Clean Architecture app with flutter_bloc, responsive_sizer, dirham_symbol, and dynamic theming"
git remote add origin https://github.com/nadeerep07/tevvit-mobile.git
git push -u origin main
```

---

## Verify All Three Repositories

After pushing, you can verify each repository's status and remote independently:

```bash
for repo in tevvit-backend tevvit-web tevvit-mobile; do
  echo "=== $repo ==="
  git -C "/Users/nadeerep/my_projects/tevvit/$repo" remote -v
  git -C "/Users/nadeerep/my_projects/tevvit/$repo" log -1 --oneline
done
```
