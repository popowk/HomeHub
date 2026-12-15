# Input: GHCR package version list. $protected is the array of published Release tags.
# Retain every non-version tag, every current Release tag and five newest version tags.
def stable: test("^v0\\.1\\.[0-9]+$");
def tags: (.metadata.container.tags // []);
def number: split(".")[-1] | tonumber;
([.[] | tags[] | select(stable)] | unique | sort_by(number) | reverse | .[:5]) as $newest |
($protected + $newest | unique) as $keep |
[.[] | select((.id|type)=="number") |
 select((tags|length)>0) |
 select(all(tags[]; stable)) |
 select(all(tags[]; . as $tag | ($keep|index($tag))==null)) |
 select((.created_at | fromdateiso8601) <= $cutoff and (.updated_at | fromdateiso8601) <= $cutoff) |
 {id, tags:tags}] | sort_by(.id) | .[:10]
