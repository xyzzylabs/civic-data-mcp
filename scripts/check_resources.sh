#!/usr/bin/env bash
# Synthetic annual releases. Exercise the installed operator and read tools.
set -euo pipefail
umask 077
bin=$1
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
pin() {
  local sum
  sum=$(shasum -a 256 "$1" | cut -d ' ' -f1)
  mv "$1" "$work/$sum"
  printf '%s' "$sum"
}
printf 'year,ward,branches,seats\n2023,East,3,200\n2023,West,2,140\n' >"$work/wide"
printf 'year;ward;metric;value\r\n2024;East;branches;3\r\n2024;East;seats;225\r\n2024;West;branches;0\r\n2024;West;seats;\r\n' >"$work/long"
printf '<html>data,unavailable</html>\n' >"$work/banner"
printf 'Error, please retry\n' >"$work/error"
printf 'period,ward,x\n2024,East,3\n' >"$work/changed"
jq -n --arg wide "$(pin "$work/wide")" --arg long "$(pin "$work/long")" \
  --arg html "$(pin "$work/banner")" --arg error "$(pin "$work/error")" --arg drift "$(pin "$work/changed")" '
  def file($id;$sha):
    {id:$id,url:("https://data.example.org/"+$id),kind:"csv",
     capture:{sha256:$sha,access_date:"2025-02-01",scope:"file"},
     annual:{series:"libraries",year:"year",group:"ward",
       measures:[{name:"branches",unit:"branches"},{name:"seats",unit:"seats"}]}};
  {schema:"resource-index/v1",catalogs:[
    {role:"publisher",id:"city",access_date:"2025-02-01",datasets:[
      {id:"facilities",title:"Public libraries",identifier:"library-counts",
       resources:[file("wide";$wide), (file("long";$long) | .annual += {metric:"metric",value:"value"}),
        file("banner";$html),file("error";$error),file("changed";$drift)]}]},
    {role:"national",id:"directory",access_date:"2025-02-01",datasets:[
      {id:"facilities",title:"Libraries",identifier:"library-counts",
       resources:[{id:"old",kind:"csv",url:"https://data.example.org/old"}]}]}]}' >"$work/input"
"$bin/civic-index" -store "$work/store" -files "$work" -manifest "$work/input" >"$work/id"
client=("$bin/civic" -store "$work/store")
"${client[@]}" audit_resources <"$work/id" >"$work/audit"
jq '.+{dataset_id:"facilities"}' "$work/id" | "${client[@]}" audit_resources >"$work/files"
jq -e '[.rows[].file | select(.state=="rejected") | .id] | sort == ["banner","changed","error"]' "$work/files" >/dev/null
jq -e '.totals | .matched == 1 and .different_url_sets == 1 and .publisher_resource_status == {"rejected":3,"file_checked":2}' "$work/audit" >/dev/null
for ward in East West North; do
  jq --arg ward "$ward" '.+{groups:[$ward],measures:["branches","seats"],from_year:2023,to_year:2024}' "$work/id" |
    "${client[@]}" answer_panel >"$work/$ward"
done
jq -es '
  map(.status)==["covered","partial","blocked"] and
  [.[0].rows[].value]==[3,200,3,225] and
  [.[1].rows[].value]==[2,140,0,null] and
  .[1].coverage.empty==1 and .[2].coverage.missing==4 and
  all(.[].rows[]; if .state=="observed" then (.evidence|length)==1 else .value==null end)' \
  "$work/East" "$work/West" "$work/North" >/dev/null
jq -s --slurpfile audit "$work/audit" --slurpfile files "$work/files" '
  def metric($n;$d): {numerator:$n,denominator:$d};
  [.[]|.rows[]|select(.state=="observed")] as $values |
  {schema:"synthetic-resource-metrics/v1",
   discovery:metric((map(select(.sources|length>0))|length);length),
   verified_files:metric($audit[0].totals.publisher_resource_status.file_checked;5),
   checked_cells:metric(($values|length);(map(.coverage.requested)|add)),
   answered:metric((map(select(.status=="covered"))|length);length),
   evidence:metric(([$values[]|select(.evidence|length>0)]|length);($values|length)),
   false_acceptance:metric(([$files[0].rows[].file | select((.id=="banner" or .id=="changed" or .id=="error") and .state=="file_checked")] | length);3)}' \
  "$work/East" "$work/West" "$work/North"
