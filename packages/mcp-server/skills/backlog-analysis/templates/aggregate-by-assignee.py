# Open issues per assignee and status.
# Pass this as the `script` of backlog_query_script; edit PROJECT and filters first.
from collections import Counter, defaultdict

PROJECT = "PROJ"  # or "all", or "A,B,C"

issues = backlog(f"issue list -p {PROJECT} -L 0 --json=issueKey,status,assignee")

by_assignee = defaultdict(Counter)
for issue in issues:
    assignee = (issue.get("assignee") or {}).get("name") or "(unassigned)"
    status = (issue.get("status") or {}).get("name") or "(unknown)"
    by_assignee[assignee][status] += 1

statuses = sorted({s for counts in by_assignee.values() for s in counts})
print("| assignee | " + " | ".join(statuses) + " | total |")
print("|---" * (len(statuses) + 2) + "|")
for assignee, counts in sorted(by_assignee.items(), key=lambda kv: -sum(kv[1].values())):
    row = [str(counts.get(s, 0)) for s in statuses]
    print(f"| {assignee} | " + " | ".join(row) + f" | {sum(counts.values())} |")
