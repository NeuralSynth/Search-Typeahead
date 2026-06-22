import argparse
import csv
import re
import sys
from collections import defaultdict

VALID = re.compile(r"^[a-z0-9 ]+$")


def parse_args():
    p = argparse.ArgumentParser(description="Preprocess Wikipedia pageview dump into query,count CSV")
    p.add_argument("input", help="raw pageview dump file (domain title views bytes per line)")
    p.add_argument("output", help="destination CSV path (query,count)")
    p.add_argument("--domain", default="en.wikipedia", help="wiki domain to keep")
    p.add_argument("--min-count", type=int, default=1, help="drop queries below this total count")
    p.add_argument("--top", type=int, default=None, help="keep only the top N queries by count (default: keep all)")
    return p.parse_args()


def normalize(title):
    text = title.replace("_", " ").strip().lower()
    if VALID.match(text):
        return text
    return None


def main():
    args = parse_args()
    counts = defaultdict(int)

    print(f"reading {args.input} (this is a full single pass; large dumps take several minutes)", file=sys.stderr)

    with open(args.input, "r", encoding="utf-8", errors="replace") as f:
        for lineno, line in enumerate(f, 1):
            if lineno % 5_000_000 == 0:
                print(f"  scanned {lineno:,} lines, {len(counts):,} unique queries so far", file=sys.stderr)
            parts = line.split(" ")
            if len(parts) < 5:
                continue
            domain, title, views = parts[0], parts[1], parts[4]
            if domain != args.domain:
                continue
            try:
                views = int(views)
            except ValueError:
                continue
            query = normalize(title)
            if query is None:
                continue
            counts[query] += views

    rows = [(q, c) for q, c in counts.items() if c >= args.min_count]
    rows.sort(key=lambda item: item[1], reverse=True)
    if args.top is not None:
        rows = rows[: args.top]

    with open(args.output, "w", encoding="utf-8", newline="") as f:
        writer = csv.writer(f)
        for query, count in rows:
            writer.writerow([query, count])

    print(f"wrote {len(rows)} queries to {args.output}", file=sys.stderr)


if __name__ == "__main__":
    main()
