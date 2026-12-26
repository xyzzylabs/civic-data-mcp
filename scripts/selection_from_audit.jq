# Transform a reviewed pair request, never a response or an inferred match.
# Pass the stable left scope column with --arg scope NAME.
($ARGS.named.scope // "") as $scope |
if (.values.keys | type) != "array" or (.values.keys | any(.period == "year") | not)
then error("annotate a year key in the value request first")
elif (.values | has("prior_upstream_sample_ids"))
then error("use current samples only and keep revision evidence in the audit")
elif $scope == "" or ([.values.keys[] | select(.left == $scope and .period == null)] | length) != 1
then error("specify one non-period left key with --arg scope NAME")
else {
  catalog_id, directory_ids, measurement,
  candidates: [(.values.left + {source_id: .left_id}), (.values.right + {source_id: .right_id})],
  keys: [.values.keys[] | {fields: [.left, .right]} + del(.left, .right) +
         (if .left == $scope then {scope:true} else {} end)]
} + (if .territory_table_ids then {territory_table_ids} else {} end) +
    (if .values.integer_counts then {integer_counts:true} else {} end)
end
