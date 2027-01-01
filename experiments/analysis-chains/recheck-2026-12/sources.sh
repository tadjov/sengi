#!/usr/bin/env bash
# Which Snowball English source each engine compiles, read from source at its release tag.
# Needs gh (authenticated) and curl. Downloads go to out/src/; the report goes to stdout.
set -euo pipefail
cd "$(dirname "$0")"
SRC=out/src
mkdir -p "$SRC"

raw() { gh api -H "Accept: application/vnd.github.raw" "repos/$1/contents/$2?ref=$3"; }
sha() { shasum -a 256 "$1" | cut -c1-16; }
commit() { gh api "repos/$1/commits/$2" --jq '.sha[0:10] + " " + .commit.committer.date + " " + (.commit.message | split("\n")[0])'; }

echo "## PostgreSQL"
for tag in REL_18_1 REL_18_4 REL_18_7; do
  raw postgres/postgres src/backend/snowball/README "$tag" > "$SRC/pg_README_$tag"
  raw postgres/postgres src/backend/snowball/libstemmer/stem_UTF_8_english.c "$tag" > "$SRC/pg_english_$tag.c"
  pin=$(grep -A1 'synced with the Snowball git commit' "$SRC/pg_README_$tag" | tail -1)
  echo "$tag README pin $pin; stem_UTF_8_english.c sha256 $(sha "$SRC/pg_english_$tag.c")"
done

echo
echo "## Elasticsearch 9.5.5"
raw elastic/elasticsearch build-tools-internal/version.properties v9.5.5 > "$SRC/es_version.properties"
grep -E '^(elasticsearch|lucene) ' "$SRC/es_version.properties"
lucene=$(awk '$1 == "lucene" {print $3}' "$SRC/es_version.properties")
raw elastic/elasticsearch modules/analysis-common/src/main/java/org/elasticsearch/analysis/common/SnowballTokenFilterFactory.java v9.5.5 \
  > "$SRC/es_SnowballTokenFilterFactory.java"
echo "snowball filter: $(grep -o 'new SnowballFilter([^)]*)' "$SRC/es_SnowballTokenFilterFactory.java")"
lucene_pins=()
for tag in "releases/lucene/9.9.1" "releases/lucene/$lucene"; do
  name=${tag##*/}
  raw apache/lucene gradle/generation/snowball.gradle "$tag" > "$SRC/lucene_snowball_$name.gradle"
  raw apache/lucene lucene/analysis/common/src/java/org/tartarus/snowball/ext/EnglishStemmer.java "$tag" \
    > "$SRC/lucene_EnglishStemmer_$name.java"
  pin=$(grep -o 'snowballStemmerCommit = "[0-9a-f]*"' "$SRC/lucene_snowball_$name.gradle" | cut -d'"' -f2)
  lucene_pins+=("$pin")
  echo "Lucene $name pins Snowball $pin; EnglishStemmer.java has the aeo grouping: $(grep -c 'g_aeo\[\]' "$SRC/lucene_EnglishStemmer_$name.java")"
done

echo
echo "## ParadeDB 0.26.8"
raw paradedb/paradedb Cargo.lock v0.26.8 > "$SRC/pdb_Cargo.lock"
grep -A3 -E '^name = "(tantivy|frostem|rust-stemmers|tantivy-stemmers)"$' "$SRC/pdb_Cargo.lock" | grep -E '^(name|version|source|checksum)'
tantivy_rev=$(grep -A2 '^name = "tantivy"$' "$SRC/pdb_Cargo.lock" | grep -o '#[0-9a-f]*' | tr -d '#')
raw paradedb/tantivy src/tokenizer/stemmer.rs "$tantivy_rev" > "$SRC/tantivy_stemmer.rs"
echo "tantivy $tantivy_rev English: $(grep -o 'English => StemmerAlgorithm::[A-Za-z]*(Algorithm::English)' "$SRC/tantivy_stemmer.rs")"
raw paradedb/paradedb tokenizers/src/manager.rs v0.26.8 > "$SRC/pdb_manager.rs"
echo "filter order in add_filters!: $(grep -o -E '\.filter(_dynamic)?\(\$?[a-z_]*(\.[a-z_]*\(\))?' "$SRC/pdb_manager.rs" | head -8 | tr '\n' ' ')"
frostem=$(grep -A1 '^name = "frostem"$' "$SRC/pdb_Cargo.lock" | awk -F'"' '/version/ {print $2}')
frostem_sum=$(grep -A3 '^name = "frostem"$' "$SRC/pdb_Cargo.lock" | awk -F'"' '/checksum/ {print $2}')
curl -sL -A "analysis-chains-recheck" -o "$SRC/frostem-$frostem.crate" "https://static.crates.io/crates/frostem/frostem-$frostem.crate"
echo "frostem-$frostem.crate sha256 $(shasum -a 256 "$SRC/frostem-$frostem.crate" | cut -d' ' -f1) (Cargo.lock $frostem_sum)"
tar -xzf "$SRC/frostem-$frostem.crate" -C "$SRC"
cat "$SRC/frostem-$frostem/upstream-pin.toml"
echo "generated English exceptions: $(grep -o -E '"(univers|inter|later|emerg|organ|past|ogist)"' "$SRC/frostem-$frostem/src/algorithms/english_stemmer.rs" | sort -u | tr '\n' ' ')"

echo
echo "## Snowball algorithms/english.sbl at each pin"
frostem_pin=$(awk -F'"' '/^commit =/ {print $2}' "$SRC/frostem-$frostem/upstream-pin.toml")
pg_pin=$(grep -A1 'synced with the Snowball git commit' "$SRC/pg_README_REL_18_7" | tail -1)
for ref in "$pg_pin" "${lucene_pins[@]}" "$frostem_pin" v2.2.0 v3.0.0 v3.0.1 v3.1.0 v3.1.1 v3.2.0 v3.2.1; do
  raw snowballstem/snowball algorithms/english.sbl "$ref" > "$SRC/english_${ref:0:8}.sbl"
  echo "${ref:0:8} english.sbl sha256 $(sha "$SRC/english_${ref:0:8}.sbl")  $(commit snowballstem/snowball "$ref")"
done
echo
echo "Commits that changed algorithms/english.sbl up to the frostem pin:"
gh api "repos/snowballstem/snowball/commits?path=algorithms/english.sbl&sha=$frostem_pin&per_page=30" \
  --jq '.[] | .sha[0:10] + " " + .commit.committer.date[0:10] + " " + (.commit.message | split("\n")[0])'
echo
for pair in "99f4cfd63a...${lucene_pins[1]}" "${lucene_pins[1]}...$pg_pin" "$pg_pin...$frostem_pin"; do
  echo "compare $pair: $(gh api "repos/snowballstem/snowball/compare/$pair" --jq '.status + ", ahead " + (.ahead_by | tostring) + ", behind " + (.behind_by | tostring)')"
done
