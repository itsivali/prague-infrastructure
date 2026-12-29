"""tailscale-policy.py — checks security/tailscale-policy.hujson (issue #147).

The file mirrors the policy saved in the Tailscale admin console (the live
one; ivali.tailscale.enablePolicy is off, nothing applies this file). It
must parse, keep the rule that lets the operator's own untagged devices
(prague, the phone) reach each other on 443 (web app, API), 8443 (ntfy) and
22000 (Syncthing), keep the policy tests that pin it, and reference only
groups it defines (an undefined group:admin made the old copy invalid).

Usage: python3 tailscale-policy.py <policy.hujson>
"""
import json
import re
import sys


def standardize(text):
    # HuJSON: // comments and trailing commas. The policy has no "//" in strings.
    text = re.sub(r"(?m)^\s*//.*$", "", text)
    text = re.sub(r"\s//[^\n\"]*$", "", text, flags=re.M)
    return re.sub(r",(\s*[}\]])", r"\1", text)


fail = []
with open(sys.argv[1]) as f:
    try:
        policy = json.loads(standardize(f.read()))
    except json.JSONDecodeError as e:
        print(f"FAIL - the policy does not parse: {e}")
        sys.exit(1)

own = {"action": "accept", "src": ["itsivali@outlook.com"], "dst": ["itsivali@outlook.com:443,8443,22000"]}
if own not in policy.get("acls", []):
    fail.append("no rule letting the operator's own devices reach each other on 443,8443,22000")

tests = policy.get("tests", [])
pinned = any(
    t.get("src") == "itsivali@outlook.com"
    and {"100.73.12.80:443", "100.73.12.80:8443", "100.73.12.80:22000"} <= set(t.get("accept", []))
    and {"100.73.12.80:22", "100.73.12.80:8080"} <= set(t.get("deny", []))
    for t in tests
)
if not pinned:
    fail.append("no policy test accepting prague on 443/8443/22000 and denying 22/8080")

# Issue #159: Funnel publishes prague's public status (:10000/status, #157).
# Only the owner's own devices get the funnel attribute, never everyone.
# New-repo #8: Funnel moves to the separate node prague-status
# (tag:public-status), owned by the operator; nothing else may use Funnel
# (prague's own name then has no public DNS). The tag reaches nothing: it
# appears in ACLs only as a destination, port 10000, for the operator.
funnel = [a for a in policy.get("nodeAttrs", []) if "funnel" in a.get("attr", [])]
allowed = [["tag:public-status"]]
if not funnel:
    fail.append("no nodeAttrs entry granting funnel (prague's public status needs it)")
elif any(a.get("target") not in allowed for a in funnel):
    fail.append(f"funnel is granted beyond tag:public-status: {[a.get('target') for a in funnel]}")
if policy.get("tagOwners", {}).get("tag:public-status") != ["itsivali@outlook.com"]:
    fail.append("tag:public-status is not owned by itsivali@outlook.com")
card = {"action": "accept", "src": ["itsivali@outlook.com"], "dst": ["tag:public-status:10000"]}
for rule in policy.get("acls", []):
    if "tag:public-status" in json.dumps(rule) and rule != card:
        fail.append(f"tag:public-status in an ACL rule other than the status card's: {rule}")
if card not in policy.get("acls", []):
    fail.append("no rule letting the operator's devices load the status card (tag:public-status:10000)")

defined = set(policy.get("groups", {}))
used = set(re.findall(r'"(group:[A-Za-z0-9_-]+)"', json.dumps(policy)))
if used - defined:
    fail.append(f"references undefined groups: {sorted(used - defined)}")

for f_ in fail:
    print("FAIL -", f_)
if not fail:
    print("ok   - policy parses, own-device rule and its tests present, funnel only for tag:public-status, groups defined")
sys.exit(1 if fail else 0)
