# The calendar

Every deadline the game has, in one place. Times are Madrid's: the game's day turns at
midnight in Spain, and the API's stamps carry the `+01:00`/`+02:00` offset.

Never work a weekday out by hand: take the stamp from the API and let `date` name the day.
Saying "viernes 19" for a Saturday has already shifted a clause deadline by a whole day once.

## Every day

| When | What |
| :--- | :--- |
| 00:00 | The daily reward resets: two claims of 100K, 200K a day. The engine claims both just after midnight ([daily-reward.md](daily-reward.md)). |
| ~00:30 | Market values move ([state.md](state.md)). |
| 19:00 | The market turns over. Free-market listings close and their bids are settled; rival listings and LaLiga's offers for my players expire; new ones are created a minute later. |

A **bid** is on a free-market player: the highest one wins at 19:00. An **offer** is on a
player a rival listed: the owner accepts one or none before his listing expires.

## Every matchday

The API gives two stamps in `week`: `openingWeekDate`, the matchday's first kick-off, and
`closingWeekDate`, when it is closed for good.

| When | What |
| :--- | :--- |
| First kick-off − 24 h | Clause payments shut ([clause-window.md](clause-window.md)). |
| First kick-off (`openingWeekDate`) | Balance must be 0 or more, or the matchday scores nothing. The panel counts down to it as the lineup closing. Clauses open again. |
| Last kick-off + a few hours (`closingWeekDate`) | The matchday closes: 03:00 on Tuesday after a Monday 21:00 game. Matchday prizes appear in the log at dawn after it. |

Not verified: whether the lineup locks as a whole at the first kick-off or player by player as
each match starts.

## Rules that count days

- **Clause lock after a signing**: 336 h, exactly 14 days ([clauses.md](clauses.md)).
- **Shields**: two per matchday, from the close of the previous one ([shield.md](shield.md)).
- **Debt**: a market bid may take the balance below zero, up to the league's `max_debt_pct` of
  the squad's value. Clauses and clause raises are paid from cash only.
- **House rules** (per league, `fantasy rules`): in our league a signing cannot be sold for 5
  days.

## Example: matchday 18

| Day | |
| :--- | :--- |
| mié 16, jue 17 | Clauses open all day. Market turns over at 19:00. |
| vie 18 14:00 | Clauses shut. |
| sáb 19 14:00 | First kick-off (SEV-RAC): balance ≥ 0, clauses open again. |
| lun 21 21:00 | Last kick-off (ATH-BET). |
| mar 22 03:00 | `closingWeekDate`. |
