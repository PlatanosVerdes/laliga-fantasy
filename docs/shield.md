# The shield

A shielded player cannot be clausulado by anybody: for 24 hours his buyout clause is simply not
payable. It costs no money, only an advert, and it expires on its own. There is no route to
remove one and none is needed, which is why the panel treats it as a countdown rather than a
state you turn on and off.

```
PUT /v1/competition/1/league/{league}/shield/player
  {"playerId":"42111060","rewardedAdType":"Blindaje","rewardedAd":1}
```

`playerId` is the squad-slot id (`playerTeamId`), not the player's own id, the same as a clause
rise. The advert is a flag with no proof attached, exactly like the daily reward
([docs/daily-reward.md](daily-reward.md)).

Who is shielded and until when comes from the squad payload, so it needs no request of its own:

```
GET /v1/competition/1/leagues/{league}/teams/{team}
  ... "isShielded": true, "shieldedEndDate": "2026-09-05T17:46:36+02:00"
```

## How the route was found

Guessing paths is what failed for the daily reward, and it fails here too: this API answers
**404 to a wrong verb**, so a POST to a route that only accepts PUT looks exactly like a route
that does not exist. `buyout/player` — which exists, it is where a clause rise goes — answers
404 to a GET.

What works is asking the same path with several verbs and reading the difference:

| Request | Answer |
|---|---|
| `POST /league/{L}/shield/player` | 405 Method Not Allowed |
| `PATCH`, `DELETE` on the same path | 405 Method Not Allowed |
| `PUT /league/{L}/shield/player`, garbage id | 404 Not Found |
| `POST /league/{L}/shield/zzzz` | 404 Not Found |

A 405 means the path is routed and the verb is not: the only verb that reached something else
was PUT. The confirmation came from a body left deliberately incomplete — `{"playerId": <a real
slot>}` and nothing more — which answered

```
400 {"code":400,"message":"The required option \"rewardedAd\" is missing."}
```

The handler named its own missing field, and no shield was spent finding out.

One caveat for the next probe of this kind: a control path matters. `POST /league/{L}/buyout/zzzz`
also answers 405, so anything under `buyout/` proves nothing on its own. `zzzz/player` and
`shield/zzzz` both answer 404, which is what makes the `shield/player` reading trustworthy.

## Scheduling it

The 24 hours are the whole problem: they are worth nothing during the hours nobody can pay a
clause anyway, which are the ones before a matchday kicks off
([clause-window.md](clause-window.md)). Buying the shield on the Thursday of a matchday spends
a chunk of its cover on hours in which no rival could have touched the player; from the first
kick-off on, everybody can, and that is the stretch worth covering.

So the shield is an appointment. `policies.Policy` carries `shield` and `shield_at`, the page
suggests the instant the window reopens, and `policies.ShieldPlan` acts on the hour:

- before it, the instruction waits and says which hour it is waiting for;
- more than `ShieldGrace` (2 h) after it, it stands down rather than covering the wrong day: a
  cycle can be missed, a whole day cannot be recovered;
- once bought, the instruction is cleared. Leaving it armed would buy another one tomorrow,
  and the shield already expires on its own.

It never spends money, which is why it is not in `Spends` and needs no cap: what is being
authorised is the moment.

## Autoblindaje

A booked shield needs somebody to pick the hour. Autoblindaje is the standing version: a switch
on one of your own players (`policies.Policy.auto_shield`, `POST /api/autoshield {id, name,
on}`) that leaves the hour to the server. `policies.AutoShieldPlan` runs in the same enforce
cycle as the booked shields and buys one only when it is worth something:

- he is yours, not shielded already, and his clause is not locked;
- the clause window is open, so a rival could pay it right now;
- some rival could pay it: his clause is within the richest rival's reconstructed cash;
- there is no shield booked by hand on him, which keeps its own hour;
- the round has a shield left once the log's and every booked one in it are counted, so an
  automatic shield never takes the place a booked one needs.

Otherwise the row says what it is waiting for, and the card shows that line under the switch.
One automatic shield per cycle, the lowest clause first, since more rivals can pay it; the next
cycle judges the rest again, which is also how a player is shielded again when his cover runs
out. The switch stays on after a shield: it is a state, not an appointment.

His shield ending, his clause unlocking and the clause window reopening are deadlines for the
engine; the cycle then waits out the last seconds and acts on the other side of the instant. Anything else that changes the answer — the switch turned
on, a rival's cash growing — waits for the next rebuild: at once when the league log moved, at
most `schedule.Ceiling` (15 min) otherwise.

## In the tool

`internal/writes` has the operation (`shield_player`) and it goes through the same two-step
guard as the rest: prepare, read the summary, confirm. It refuses to shield a player who
already is, naming the hour the current one runs out, because the second advert would buy
nothing.

`fantasy raid list` and the page's two clause sections show the window. The drawer of one of
your own players has one button, "Blindar 24h", because buying it and scheduling it are the same
decision taken at different hours: it asks when, with the reopening already filled in, and
"ahora" is one of the answers — that one goes through the two-step confirmation, since it is a
write.

There is no limit endpoint. `/shield`, `/shields` and every `check-shield` shape answer 404, so
whether the game caps how many can be shielded in a day is not knowable from here: the answer
will arrive as a refusal on the day it is hit, and the message travels to the page.
