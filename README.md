# Narcotics &amp; Dangerous Drugs Register

A free, single-binary controlled-drugs register for pharmacies and clinics in **India** and the **Philippines**. Every running balance is **derived by replaying the entries**, never stored. The log is **append-only and hash-chained** with SHA-256, and a verify operation names the exact entry where the chain breaks.

It runs on your own machine, serves a small web interface from the binary itself, and stores everything in one local JSON file. Nothing is sent anywhere.

> **This is a record-keeping aid. It is not legal advice and it does not make anyone compliant.** It ships no schedule classifications, no prescribed register layout, no retention periods and no penalty figures — see *Scope and accuracy*.

## What it does

A controlled-drugs register is the one book where a discrepancy is not a bookkeeping problem. Five things about this one are structural rather than cosmetic, and each is a decision about what the tool refuses to do.

### 1. The balance is derived, never stored

There is no balance field anywhere in the data model — not on a drug, not on an entry, not on the register. Every figure is the sum of the effects of every entry for that drug, replayed in order, recomputed on every call. A stored total is the single thing that makes a controlled-drugs register worthless when it is wrong, because it can be edited into agreement with a shortfall.

The corollary: **an issue larger than the derived balance is refused outright, with nothing recorded.**

```
REFUSED: issuing 19.501 ampoule of Pethidine injection 50 mg/mL would take the
balance below nought — the register holds 19.5 ampoule. Nothing has been
recorded. Either the quantity is wrong, or a receipt has not been entered, or
stock is missing: count the stock and find out which before you record anything
```

### 2. Append-only, with no exceptions

No edit path and no delete path exists — not in the domain, not in the HTTP API, not in the interface. A mistake is corrected by appending a **reversing entry** that cancels the whole of one earlier entry, references it by number, and states a reason, which is required. The original stays in the register, visibly reversed.

```
no.  recorded at            entry                         in    out   balance
 2   2026-12-15 04:38:48   Received                      20          20
 3   2026-12-15 04:38:48   Issued  [cancelled by 4]            0.5   19.5
 4   2026-12-15 04:38:48   Correction — cancels issue 3   0.5        20
```

A correction cannot itself be corrected, and an entry cannot be corrected twice. Reversing a *receipt* takes that stock back out, so it is refused if that would drive the balance below nought.

### 3. Two dates, never conflated

Every entry carries the time it was **recorded**, taken from the machine clock when the entry is appended. A caller cannot supply, choose or back-date it, and an entry whose recording time would fall before the entry above it is refused outright — put the clock right and record it again.

Separately, and labelled as your own assertion, an entry may carry the date you say the stock actually moved. The register never uses it to order entries or work out a balance. A stated movement date earlier than one on a row above it is flagged on the row, not refused: writing up Saturday's entry on Monday is ordinary, but it is the first thing a reader asks about.

### 4. Tamper-evident, and honest about the limit

Each entry stores the SHA-256 hash of the previous entry together with its own content, in a canonical, length-prefixed form written by hand so the hashed bytes cannot shift under a library change. **Verify** re-walks the chain and reports the first entry that does not hold up, by entry number and by position in the file:

```
CHAIN BROKEN at entry 4 (position 4 in the file)
entry 4 has been altered: its contents now hash to a91c4f0b2e77…, but the hash
stored with it is 3d5e8a1c90bb…. Compare it against your printed or exported
copy to see what was changed
```

It catches alteration, deletion from the middle, insertion, reordering, and back-dating — including where somebody who understands the scheme recomputed the hashes to match.

It cannot, on its own, catch entries removed from the **end** of the file; there is nothing left to disagree with. That is what the **head hash** is for: one value committing to the entire register, printed at startup, shown on screen and written into the foot of every export. Record it, hand it back to Verify next time, and truncation is caught too.

What no hash chain can show is that what was typed in was true.

### 5. Exact quantities, explicit units

Every quantity is a whole number of thousandths of that drug's own unit — exact for tablets, capsules, patches, ampoules and vials, and exact to a thousandth of a millilitre. It is never parsed, stored, added or printed through a binary float at any point, including on the wire: quantities travel as JSON **strings**, because a JSON number would be read back by a browser as a 64-bit float. The unit is explicit in the data model, the interface and the export, and cannot be changed once anything is recorded against the drug.

### And a stock count that records nothing

Compare a physical count against the derived balance and get the difference in plain words. There is deliberately **no way to adjust the register to agree with a count** — the feature most stock tools have, and the one this tool refuses.

## Who it's for

Small pharmacies, clinics, nursing homes, dispensaries and hospital wards in India and the Philippines that hold and dispense narcotic or psychotropic drugs — the ones without a pharmacy information system, where the register is a bound book and the person keeping it is also the person dispensing.

It is not a dispensing system, not a stock-ordering system, and not a prescription validator.

## The named rules

Controlled substances are regulated in both markets and the instruments are real. **This tool names them and reproduces none of their content.**

| Market | Instrument | What this tool takes from it |
| --- | --- | --- |
| India | Narcotic Drugs and Psychotropic Substances Act, 1985, and the **NDPS Rules** made under it (with state NDPS rules alongside) | Nothing but the name. No schedule, no form, no period, no penalty. |
| India | Drugs and Cosmetics Act, 1940, and its Rules | Nothing but the name. |
| Philippines | Comprehensive Dangerous Drugs Act of 2002 (**Republic Act No. 9165**), administered by **PDEA**, with the **FDA** regulating the establishments that handle them | Nothing but the name. |

The table is short because the tool asserts nothing. See *Scope and accuracy* for exactly what it declines to state and why.

## Install and run

One binary, nothing outside the Go standard library. With Go 1.25 or later:

```sh
# build it once, then run the binary anywhere
go build -o narcotics-dangerous-drugs-register .
./narcotics-dangerous-drugs-register

# or run it straight from the source directory
go run .

# choose a different port or data file
./narcotics-dangerous-drugs-register -addr 127.0.0.1:8137 -data ~/cd-register.json
```

Then open <http://127.0.0.1:8080/>.

| Flag | Default | Meaning |
| --- | --- | --- |
| `-addr` | `127.0.0.1:8080` | Address to listen on. Loopback only, so the tool is not reachable from your network. |
| `-data` | `./narcotics-dangerous-drugs-register-data.json` | Path to the local data file. |

Run the tests with `go test ./...`. Gates: `gofmt -l .` empty, `go vet ./...`, `go test ./...`.

Start on the **Drug list** tab. It is empty on purpose. Add the drugs you actually hold, then record your opening stock as a receipt with a note saying so.

### The drug list format

Download a blank template from the interface, or write the CSV yourself:

```
id,name,strength,form,unit,schedule,schedule_source,notes,retired
```

`unit` is the smallest thing you count the drug in — tablet, capsule, ampoule, mL, patch — and every quantity you record is in that unit. `schedule` is the classification you are working to, in your own words. `schedule_source` is the instrument, notification or circular you took it from, so the next person can check it; a classification with no source loads with a warning, never a refusal.

## Where your data is stored, and who can read it

In the single JSON file named by `-data`, holding your drug list, every entry, and the prescriber names, patient names and patient references on them. The path is printed when the tool starts and shown in the interface. Back it up by copying that one file.

It is written with owner-only permissions, and written atomically — to a temporary file in the same directory, then renamed into place — so an interrupted write cannot corrupt what you already had. A write that cannot reach the disk rolls the entry back out of memory, because an entry the running program believes in and the file does not is a phantom movement.

**Who can read it:** anyone who can read that path on this computer, and anyone who can read a backup of it. Owner-only permissions on a shared or administered machine still mean the owner *and anyone with administrator rights*. Nothing is sent anywhere by this tool — no account, no telemetry, no analytics, no update check, no third-party script or font, and no connection to any regulator's system — so where that file sits, and who has the password to this machine, is the whole of its security.

A file whose chain has been broken still loads, exactly as it was found. The tool reports the break rather than repairing it: a register that quietly re-hashed what it found would destroy the only evidence there was.

## The regulator export

The register exports as a CSV, and **its layout is this tool's own working layout. It is not a prescribed register format.** We could not source the currently prescribed field order for either market, and shipping an invented one that merely looks official is how a pharmacy ends up handing an inspector the wrong document. The file says so on its own first line, before anything else:

```
THIS LAYOUT IS THIS TOOL'S OWN WORKING LAYOUT AND IS NOT A PRESCRIBED REGISTER
FORMAT. Check it against the register format currently prescribed for you before
relying on it. This file is a record-keeping aid, not legal advice, and does not
make anyone compliant.
```

Every entry's hash and previous hash travel in the export, and the head hash is written at the foot, so a filed or printed copy commits to the state of the register at the moment it was taken. The prescriber and patient columns can be withheld for a copy that leaves the building for any reason other than inspection; withheld columns are marked as withheld rather than left blank.

## Scope and accuracy

**What it does NOT do.** Everything below is a deliberate refusal, not a gap:

- **No schedule classifications, for either market.** Which substances sit in which schedule is set by notification and changes. A plausible list shipped in software would be wrong somewhere, would be believed anyway, and would be believed *because* it came out of a computer. The drug list is yours to populate, with a column recording where each classification came from.
- **No prescribed register layout.** See above. The export says what it is, on its first line, in the interface and here.
- **No retention periods.** How long a register must be kept, and in what form, is set by the rules that apply to you. This tool keeps everything and deletes nothing — a property of being append-only, not a statement about any retention rule.
- **No penalty figures.** Not a fine, not a term, not a multiplier. Nothing here tells you what happens if the register is wrong.
- **No reporting thresholds, forms or filing deadlines.** The tool exports a file. It does not know what you must file, to whom, or when.
- **No fee table and no prices.** There is no money in this tool at all.
- **No view on who may keep the register, witness an entry or dispense.** Those are questions about your licence and your staff. The tool asks who recorded an entry and who witnessed it, and records exactly what you type.
- **It does not validate a prescription, check a licence, or talk to any system.**

**What the hash chain does not prove.** That what was typed in was true. It shows nothing has changed since it was recorded. It cannot show that a movement which never happened was not recorded, or that one which did happen was recorded at all. A quantity typed wrongly stays wrong — correctly hashed, and still wrong.

**It knows only what you typed in.** A movement you did not enter cannot appear anywhere.

Confirm the register format, the classifications, the retention period and every requirement with the authority that applies to you — your state drugs controller or the Narcotics Control Bureau in India, PDEA or the FDA in the Philippines — before relying on anything produced here.

## Part of Open MSME

One of a set of free, offline-first tools for micro and small businesses in India and the Philippines: <https://sreenivas-sadhu-prabhakara.github.io/openmsme/>

About this tool: <https://sreenivas-sadhu-prabhakara.github.io/narcotics-dangerous-drugs-register/>

MIT licensed.
