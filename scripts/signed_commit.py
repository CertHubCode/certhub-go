"""Commit the working tree's changes to a branch through GitHub, as the app whose token is in GH_TOKEN.

Used by `.github/workflows/spec-sync.yml`; a copy of certhub-python's scripts/signed_commit.py.
A commit made with `git commit` and pushed by a bot is unsigned, and the org's SignedCommits ruleset refuses unsigned commits on `main`.
GraphQL `createCommitOnBranch` makes GitHub create and sign the commit as the app
(maintenance), the same way CertHubLib's `rollout.yml` opens its dependency PRs.

The commit is made on `tmp/<branch>` at the base commit, then `<branch>` is pointed at
it, so the PR branch never equals the base (GitHub would close an open PR whose head
equals its base). Prints the new commit's sha.

    python3 scripts/signed_commit.py --repo CertHubCode/certhub-go --branch chore/spec-sync \
        --message "chore: regenerate from certhub-python specs" specs api apis_gen.go
"""

from __future__ import annotations

import argparse
import base64
import json
import subprocess
import sys
from pathlib import Path

QUERY = "mutation($input: CreateCommitOnBranchInput!) { createCommitOnBranch(input: $input) { commit { oid } } }"
PAYLOAD_LIMIT_BYTES = 35 * 1024 * 1024


def run(*args: str, check: bool = True, stdin: str | None = None) -> subprocess.CompletedProcess[str]:
    return subprocess.run(args, check=check, capture_output=True, text=True, input=stdin)


def file_changes(paths: list[str]) -> dict[str, list[dict[str, str]]]:
    """The working tree's changes under `paths` (tracked and untracked), as fileChanges."""
    status = run("git", "status", "--porcelain", "--untracked-files=all", "--no-renames", "-z", "--", *paths).stdout
    additions: list[dict[str, str]] = []
    deletions: list[dict[str, str]] = []
    for entry in filter(None, status.split("\0")):
        code, path = entry[:2], entry[3:]
        if "D" in code:
            deletions.append({"path": path})
        else:
            additions.append({"path": path, "contents": base64.b64encode(Path(path).read_bytes()).decode()})
    return {"additions": additions, "deletions": deletions}


def set_ref(repo: str, branch: str, sha: str) -> None:
    exists = run("gh", "api", f"repos/{repo}/git/ref/heads/{branch}", check=False).returncode == 0
    if exists:
        run(
            "gh",
            "api",
            "--silent",
            "-X",
            "PATCH",
            f"repos/{repo}/git/refs/heads/{branch}",
            "-f",
            f"sha={sha}",
            "-F",
            "force=true",
        )
    else:
        run(
            "gh",
            "api",
            "--silent",
            "-X",
            "POST",
            f"repos/{repo}/git/refs",
            "-f",
            f"ref=refs/heads/{branch}",
            "-f",
            f"sha={sha}",
        )


def delete_ref(repo: str, branch: str) -> None:
    run("gh", "api", "--silent", "-X", "DELETE", f"repos/{repo}/git/refs/heads/{branch}", check=False)


def signed_commit(repo: str, branch: str, base_oid: str, message: str, changes: dict) -> str:
    staging = f"tmp/{branch}"
    set_ref(repo, staging, base_oid)
    payload = json.dumps(
        {
            "query": QUERY,
            "variables": {
                "input": {
                    "branch": {"repositoryNameWithOwner": repo, "branchName": staging},
                    "expectedHeadOid": base_oid,
                    "message": {"headline": message, "body": "Opened by .github/workflows/spec-sync.yml."},
                    "fileChanges": changes,
                }
            },
        }
    )
    if len(payload) > PAYLOAD_LIMIT_BYTES:
        raise RuntimeError(f"commit payload is {len(payload)} bytes, over the API limit")
    result = run("gh", "api", "graphql", "--input", "-", check=False, stdin=payload)
    if result.returncode != 0 or '"errors"' in result.stdout:
        delete_ref(repo, staging)
        raise RuntimeError(f"createCommitOnBranch failed: {(result.stdout or result.stderr)[:1500]}")
    oid = json.loads(result.stdout)["data"]["createCommitOnBranch"]["commit"]["oid"]
    set_ref(repo, branch, oid)
    delete_ref(repo, staging)
    return oid


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--repo", required=True, help="owner/name")
    parser.add_argument("--branch", required=True)
    parser.add_argument("--message", required=True)
    parser.add_argument("paths", nargs="+", help="only changes under these paths are committed")
    args = parser.parse_args(argv)

    changes = file_changes(args.paths)
    if not changes["additions"] and not changes["deletions"]:
        print("nothing to commit", file=sys.stderr)
        return 1
    base_oid = run("git", "rev-parse", "HEAD").stdout.strip()
    print(signed_commit(args.repo, args.branch, base_oid, args.message, changes))
    return 0


if __name__ == "__main__":
    sys.exit(main())
