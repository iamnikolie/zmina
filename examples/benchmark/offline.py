"""Synthetic fixture for checking the adapter protocol. Prices are illustrative."""
import json
import sys

request = json.load(sys.stdin)
variant = request["variant"]
answer = request["input"]
if variant["strategy"] == "normalize":
    answer = answer.strip()
print(json.dumps({"answer": answer, "cost_micros": 20 * len(variant["team"])}))
