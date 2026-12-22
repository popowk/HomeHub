flatten as $prs |
[$prs[] | select(.state=="open") |
    .base.ref, (select(.head.repo.full_name==$repo) | .head.ref)] as $busy |
$branches | flatten[] |
select(.protected==false and .name!="main") as $branch |
select($busy | index($branch.name) | not) |
first($prs[] |
    select(.merged_at and .base.ref=="main" and .head.repo.full_name==$repo and
           .head.ref==$branch.name and .head.sha==$branch.commit.sha) |
    select((.head.sha | test("^[a-f0-9]{40}$")) and
           (.merge_commit_sha | test("^[a-f0-9]{40}$")))) |
[.head.ref, .head.sha, .merge_commit_sha] | @tsv
