# Technician Visit Payout & Incentive Engine

Part of **Open MSME**, open-source tools for micro and small businesses in India and the Philippines: <https://sreenivas-sadhu-prabhakara.github.io/openmsme/>

## What it does

It works out each field technician's pay for a calendar month from the jobs they closed, under your firm's own pay rules:

- **Pay rules** that you define: visit pay by job type, distance slabs (a flat amount up to and including each limit, plus an optional rate per km on the excess past the top slab), parts and AMC commission percentages, a callback penalty with a window in days, a no-show penalty, and monthly base pay per technician.
- **Versioned rules.** A change is a new version with an effective date. A job is priced by the version in force on its close date, and base pay by the version in force on the 1st of the month. If a new version would change an issued slip, you are shown which slip before anything is saved.
- **An append-only job log.** Jobs, callbacks, corrections and voids are recorded and never edited or deleted. A correction names the entry it replaces and the reason. Totals are worked out again from the log each time, and they come out the same whatever order the log holds them in.
- **A payout slip.** Each line says what it is for, how it was worked out and which rule version set the rate. Issuing a slip freezes a copy. A later change shows on the slip as "changed since slip #n", with the difference, until a revised slip is issued.

## Who it's for

Service firms (AC, appliance, solar, RO, pest control, repair) that pay field technicians per visit, per km and on parts or AMC commission, and that currently do it in a spreadsheet.

## The named rules it implements

The pay rules are the firm's own. The tool prints no statutory rate. One named rule is used, and only as the reason for a default warning threshold the user can change:

| Rule | What the tool does with it | Source (checked 2026-12-29) |
|---|---|---|
| India, Code on Wages, 2019, s.18(3): total deductions in a wage period may not exceed 50% of the wages | Default for "flag a slip when penalties exceed __% of earnings" (user-editable; 0 turns it off). The tool never caps or removes a penalty. | <https://www.advocatekhoj.com/library/bareacts/codeonwages/18.php> (bare text of s.18(3) read 2026-12-29) |
| Philippines, Labor Code, Article 113 (wage deduction), as commonly cited: deductions from an employee's wages only in listed cases | Named in the UI note under penalties: a penalty may not be deductible from an employee's wages at all. The article number is from secondary sources and may differ under the renumbered Labor Code. Check current rules. | <https://www.respicio.ph/commentaries/are-employer-fines-or-wage-deductions-legal-philippine-labor-code>; DOLE eFOI <https://foi.gov.ph/agencies/dole/salary-deduction-for-no-valid-reason> |

Both apply only to employees. Whether a technician is an employee or a contractor is not something this tool decides.

### How the arithmetic works

- Money is whole paise or centavos in an `int64`, distance is tenths of a km, and percentages are basis points. No binary floats.
- Commission is `amount x rate`, rounded half up to the paisa on each line. Per-km excess is rounded the same way. Slip totals are the exact sum of the lines.
- Typed numbers accept a comma only as a thousands separator in Indian (1,00,000) or international (100,000) grouping. `1,5`, `1,00,00` and `80,50` are refused with a message that quotes what was typed.
- A distance slab includes its upper limit: 15.0 km falls in "up to 15 km".
- The callback window includes its last day: a callback exactly N days after closing is penalised. One penalty per job: if several callbacks fall inside the window, only the earliest is penalised. The penalty uses the rules that governed the original job, and is charged in the callback's month to the technician who closed the job.

## Install and run

Go 1.25 or later, standard library only:

```sh
go build -o technician-visit-payout-incentive-engine .
./technician-visit-payout-incentive-engine                      # http://127.0.0.1:8080/
./technician-visit-payout-incentive-engine -addr 127.0.0.1:8137 -data ~/payouts.json
go test ./...
```

Data is kept in one JSON file (`-data`, default `./technician-visit-payout-incentive-engine-data.json`), written atomically with mode 0600. **Who can read it:** the operating-system account that runs the tool, and any administrator of that machine. Anyone with a copy of the file can read every technician's name and pay. An empty or damaged file is refused at start-up; the tool never opens it as a blank book. Back it up by copying the file while the tool is stopped. The tool makes no outbound network call. Writes are accepted only as `application/json` from the tool's own page, so another website open in the same browser cannot post to it.

The explainer page with a worked example is in `docs/`.

## Scope and accuracy: what it does NOT do

- It does not check pay against minimum-wage law, and does not work out PF, ESI, SSS, PhilHealth, Pag-IBIG, professional tax, TDS or withholding tax. The slip is the firm's own working, not a statutory wage slip.
- It does not prorate base pay for a part month (joining or leaving mid-month). Base pay goes to every technician listed in the rule version in force on the 1st. To stop paying someone base pay, record a new rule version without them.
- Commission is paid on the amount typed, whether or not the customer has paid. Returns are not netted off automatically; correct the job instead.
- A negative month is shown as negative and flagged. It is not carried forward.
- It does not record that a slip was paid, and does not send it anywhere. Print it, or show it on screen.
- A callback recorded against a job that is later voided or renumbered is charged to nobody. It is listed as a problem on the month overview.
- Pay months are calendar months only.
- One firm, one currency (INR or PHP), fixed once the first rules are recorded.

## Licence

MIT. See `LICENSE`.
