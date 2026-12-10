# Cortex outcome evaluation, Stage 1b: pre-registration, version 2

Version 2, 2026-12-10. It amends [version 1](cortex-outcome-stage1b-preregistration.md)
(PR #877, merged as 2efdefc) for one reason: the version 1 run stopped part
way through, and this version completes it. Everything version 1 fixes stays
fixed: questions, tasks and digests, requirement types, arms, memory,
procedure, model, metrics, analysis, power, decision rule and the $700 cap.
This file states only what changes. Results are reported against version 2.

Harness: [tools/cortex-outcome-eval](../../tools/cortex-outcome-eval/README.md)
at the commit that adds this file.

## What happened in version 1

The run started on 2026-12-07 at 07:56:53Z. 207 of the first 208 cells of the
seeded order ran normally; the exception is position 206, which the limit
cut off mid-session. At 11:50:20Z the subscription the sessions ran on reached
its weekly usage limit, and every request after that got HTTP 429
`usage_limit_reached`.

- **How the runner handled it.** It treated each 429 as an infrastructure
  failure: it retried once at once, and then recorded the cell as failed
  twice. It worked through the remaining 351 cells in 28 minutes, about 3
  seconds and $0 each, and ended without a stop reason.
- **What came out.** 207 valid sessions and 351 cells with no session. Three
  of the 351 had paid first attempts that the limit cut off mid-session.
- **Spend.** $91.91 at list price.
- **The runner's "909 sessions".** It counts attempts: 558 first attempts plus
  351 retries.

The analysis lane ran the version 1 analysis on the 207 valid cells. Those
interim figures have been seen, so they are stated here:

- **C1 (search − none):** +43.9 points over 33 tasks, p 8e-5.
- **C2 (due − search):** +1.8 points over 37 tasks, 95% interval −12.2 to
  +15.8.

That interim result is superseded by the analysis over all 558 cells below.
The 207-cell analysis was not a planned interim look: version 1 has none. The
decision to complete the run was made by the coordinator, with the owner's
agreement, after those figures were known. Nothing in this version was chosen
in response to them: version 2 changes no task, arm, test or threshold, and
runs every cell that version 1 left unrun.

## Cells to run

Version 2 runs exactly the 351 cells that have no valid session. They are
version 1's seeded order (`random.Random(20261208)` over all 558 (task, arm,
run) triples) at positions 206 and 208–557, run in that order, three at a
time. The list below gives each cell's position and name. As a file of tab-separated lines,
"position, tab, cell", one per line with a trailing newline, it has SHA-256
`2c33f12ff1c0213c3cc00e3ad06ebf3235c6ea1d209a22b9705f4806e8559cad`.

Each of these cells gets a fresh first attempt and, under version 1's rule, one
rerun. Version 1's rate-limited attempts do not count as attempts: no session
ran in them. Their directories are moved aside, not deleted, and kept with
the run data.

## Changes

1. **The runner holds on a usage limit.** A session counts as a usage-limit
   hold when any event in its stream carries `api_error:
   "usage_limit_reached"`. On a hold, `run_all1b.py` does three things:
   - it moves the session's directory to `held/<cell>.<n>`;
   - it starts no further session;
   - it writes the hold, with the limit type and reset time, to `stop.json`,
     and exits with status 3.

   A hold is neither a rerun nor an infrastructure failure. The cell is not
   counted and stays unrun, and its spend is still charged against the cap.
   Sessions already running finish and are graded or held on their own
   result. Once the limit resets, a restart picks up the unrun cells in the
   same order under the same rules. If the hold happens on a rerun, the
   failed first attempt moves aside with it, so a restart gives the cell a
   fresh attempt and one rerun. Every other API error is still rerun once. `scripts/test_run_all1b.py` checks both behaviours with stand-in
   session and grading scripts and no paid session.
2. **The load wait is part of the runner.** The runner waits before starting
   each session while the one-minute load average is above 20. Version 1 ran
   with this as a logged deviation.
3. **Projection check for the remaining cells.** Version 1's check fires at
   $350, which version 2 is not expected to reach. Version 2 adds a second
   check after its first 30 valid sessions. The two checks are separate:
   each runs once when its own trigger is reached, and either one stops the
   run if its projection is too high. The projection is:

   spend so far + mean cost per valid session × cells remaining × 1.10

   The mean includes version 1's valid sessions as well as version 2's.
   The run stops and reports if that is above $700. The $350 check stays, and
   so does the hard cap with $15 reserved per running session.
4. **The analysis counts valid sessions only in the cost and process
   figures.** In version 1, `analyze1b.py` counted a session whose stream
   ended in an API error as a session costing $0. That changed none of the
   hypothesis tests or totals. It did change per-session means and medians
   and the counts behind the process metrics. They now count only sessions
   with a final result and no infrastructure failure. The script also takes
   `EVAL1B_ANALYSIS_OUT` to write its output somewhere other than the run
   directory.
5. **Claude Code build pinned to the version 1 build.** Every valid version 1
   session ran Claude Code 2.1.337. Version 2 runs the same build through
   `EVAL_CLAUDE_BIN`, not whatever is installed at the time, and records the
   version of each session.
   - The looptender build is unchanged: aadb35d, SHA-256
     `19fa323c23429c6c6eb3dd96d1ed3f0dea9cef9e77cd84f8a8f6667e245bd6f1`.
   - The model is unchanged: `claude-opus-5-5` at medium effort.
   - The per-arm sandbox checks run again before the first session.

## Budget

| | |
| --- | --- |
| Cap, version 1 and version 2 together | $700 |
| Spent in version 1 | $91.91 |
| **Remaining** | **$608.09** |
| Expected for version 2 (351 × $0.44, version 1's mean per valid session) | about $155 |
| With version 1's 10% margin | about $170 |
| Expected total | about $260 |

The runner counts version 1's spend, including the moved-aside attempts, when
it starts, so the cap and the projection cover both versions.

## Combining the data

Version 1's 207 valid cells and version 2's 351 cells form one dataset of 558
cells. The pre-registered analysis (`analyze1b.py` at this commit) runs once
over all of it. A cell's runs are whichever runs exist under `runs/`: the
analysis does not distinguish versions. Per-session cost and process figures
are reported per version as well, as exploratory figures, because the two
versions ran days apart.

## If a cell fails again

- **Infrastructure failure, not a usage limit.** It is rerun once. If the
  rerun fails too, version 1's rule applies: the cell is left out of the
  primary analysis, and the sensitivity analysis counts it as unresolved.
- **Timeout.** A timeout is an outcome, as in version 1, and is not rerun.
- **Usage-limit hold.** The run holds and is restarted after the reset. A hold
  never consumes a cell's attempt.
- **The run cannot complete.** If the cap or the projection check stops the
  run, or the owner stops it, the analysis is reported over the cells that
  exist, and the results say how many are missing and why.

## Cell list

```
206 urfave-cli-2414-due-r2
208 werkzeug-3298-search-r2
209 packaging-1548-none-r1
210 packaging-1306-none-r2
211 validator-1224-none-r1
212 urfave-cli-2377-search-r1
213 chi-1185-due-r1
214 lo-931-search-r2
215 click-3860-search-r3
216 urfave-cli-2465-search-r3
217 werkzeug-3298-none-r2
218 packaging-1306-none-r3
219 chi-1185-search-r2
220 chi-1148-none-r2
221 urfave-cli-2497-none-r1
222 validator-1706-none-r3
223 urfave-cli-2443-due-r3
224 more-itertools-1211-none-r2
225 urfave-cli-2377-none-r3
226 werkzeug-3325-none-r2
227 click-3704-due-r2
228 urfave-cli-2468-due-r2
229 lo-928-due-r2
230 validator-1649-search-r2
231 more-itertools-1211-due-r2
232 chi-1185-none-r2
233 werkzeug-3288-due-r1
234 validator-1706-search-r3
235 urfave-cli-2386-due-r3
236 urfave-cli-2468-due-r3
237 lo-931-none-r1
238 urfave-cli-2474-search-r1
239 werkzeug-3336-due-r1
240 click-3818-search-r1
241 more-itertools-1248-none-r2
242 validator-1224-due-r3
243 werkzeug-3327-due-r3
244 packaging-1460-due-r3
245 click-3637-search-r1
246 more-itertools-1211-search-r3
247 validator-1224-none-r2
248 urfave-cli-2449-search-r1
249 urfave-cli-2474-due-r1
250 validator-1616-none-r1
251 click-3865-none-r2
252 click-3777-none-r1
253 more-itertools-1116-search-r2
254 click-3860-none-r1
255 lo-923-due-r1
256 more-itertools-1248-due-r3
257 urfave-cli-2465-due-r1
258 click-3704-none-r2
259 click-3902-due-r3
260 validator-1649-none-r2
261 lo-923-none-r2
262 validator-1706-none-r2
263 urfave-cli-2497-due-r2
264 packaging-1477-none-r3
265 packaging-1485-search-r3
266 attrs-1571-due-r1
267 click-3865-search-r2
268 werkzeug-3327-due-r2
269 lo-931-due-r2
270 lo-923-search-r2
271 packaging-1475-search-r3
272 urfave-cli-2412-due-r1
273 click-3637-due-r3
274 chi-1195-search-r1
275 packaging-1477-due-r3
276 urfave-cli-2421-none-r2
277 werkzeug-3336-due-r3
278 packaging-1548-none-r2
279 urfave-cli-2501-none-r3
280 lo-928-search-r1
281 packaging-1555-none-r3
282 chi-1214-none-r2
283 urfave-cli-2412-search-r3
284 lo-925-none-r1
285 click-3865-due-r3
286 attrs-1592-due-r2
287 validator-1706-search-r2
288 urfave-cli-2429-search-r2
289 werkzeug-3288-due-r3
290 click-3704-search-r1
291 urfave-cli-2460-search-r1
292 click-3865-search-r3
293 urfave-cli-2465-search-r1
294 packaging-1457-due-r1
295 urfave-cli-2393-due-r3
296 chi-1148-none-r1
297 urfave-cli-2429-none-r2
298 lo-928-none-r1
299 click-3818-search-r2
300 click-3637-due-r1
301 urfave-cli-2497-search-r1
302 validator-1224-due-r2
303 packaging-1306-search-r2
304 packaging-1548-search-r3
305 chi-1148-search-r3
306 urfave-cli-2393-search-r1
307 werkzeug-3336-due-r2
308 click-3884-none-r2
309 packaging-1555-due-r3
310 urfave-cli-2414-search-r3
311 click-3865-none-r1
312 packaging-1494-none-r1
313 packaging-1457-search-r1
314 urfave-cli-2493-search-r3
315 lo-931-none-r2
316 werkzeug-3325-none-r3
317 validator-1697-search-r1
318 lo-924-none-r1
319 chi-1195-due-r1
320 lo-925-none-r2
321 click-3818-due-r1
322 packaging-1462-none-r3
323 urfave-cli-2449-none-r3
324 urfave-cli-2386-none-r3
325 validator-1224-search-r2
326 click-3637-none-r2
327 urfave-cli-2497-none-r2
328 urfave-cli-2501-search-r1
329 werkzeug-3325-due-r1
330 werkzeug-3336-none-r1
331 more-itertools-1248-due-r2
332 packaging-1477-search-r3
333 chi-1148-due-r3
334 lo-928-none-r2
335 validator-1697-none-r2
336 packaging-1555-due-r1
337 packaging-1306-search-r3
338 attrs-1592-none-r1
339 urfave-cli-2393-none-r2
340 click-3878-none-r3
341 validator-1706-due-r3
342 packaging-1548-due-r1
343 validator-1649-due-r1
344 urfave-cli-2386-search-r1
345 packaging-1462-search-r2
346 lo-925-none-r3
347 werkzeug-3298-due-r3
348 urfave-cli-2227-due-r1
349 urfave-cli-2474-due-r2
350 validator-1616-search-r2
351 validator-1649-search-r3
352 click-3878-due-r3
353 click-3704-due-r1
354 lo-931-search-r3
355 urfave-cli-2468-none-r1
356 urfave-cli-2377-search-r2
357 lo-928-search-r3
358 validator-1706-due-r2
359 packaging-1475-none-r3
360 lo-923-search-r1
361 werkzeug-3273-search-r3
362 werkzeug-3273-due-r3
363 packaging-1457-none-r3
364 urfave-cli-2460-search-r2
365 packaging-1494-due-r1
366 urfave-cli-2443-none-r1
367 validator-1697-search-r3
368 attrs-1592-search-r1
369 packaging-1460-none-r3
370 urfave-cli-2227-due-r3
371 urfave-cli-2377-search-r3
372 lo-928-none-r3
373 validator-1649-due-r2
374 urfave-cli-2497-due-r3
375 urfave-cli-2501-due-r2
376 urfave-cli-2493-due-r3
377 chi-1195-none-r3
378 packaging-1475-none-r2
379 packaging-1477-none-r2
380 lo-931-due-r1
381 werkzeug-3327-due-r1
382 click-3637-due-r2
383 packaging-1494-none-r2
384 packaging-1460-due-r1
385 urfave-cli-2493-none-r2
386 lo-923-due-r3
387 werkzeug-3288-none-r2
388 click-3865-none-r3
389 click-3860-due-r3
390 packaging-1473-due-r2
391 lo-931-none-r3
392 urfave-cli-2460-none-r2
393 click-3902-none-r3
394 werkzeug-3325-search-r3
395 urfave-cli-2377-none-r1
396 werkzeug-3298-none-r1
397 validator-1649-due-r3
398 more-itertools-1211-search-r2
399 werkzeug-3325-search-r1
400 more-itertools-1116-due-r3
401 attrs-1592-none-r3
402 validator-1649-none-r3
403 packaging-1457-due-r3
404 urfave-cli-2227-due-r2
405 urfave-cli-2449-due-r1
406 validator-1616-search-r1
407 chi-1214-due-r1
408 chi-1195-due-r3
409 click-3865-search-r1
410 lo-924-none-r3
411 werkzeug-3325-none-r1
412 urfave-cli-2393-due-r2
413 urfave-cli-2465-search-r2
414 urfave-cli-2443-due-r2
415 click-3860-none-r2
416 urfave-cli-2377-none-r2
417 attrs-1571-search-r2
418 packaging-1462-due-r1
419 werkzeug-3288-search-r1
420 chi-1195-none-r1
421 chi-1148-search-r2
422 more-itertools-1248-search-r1
423 click-3878-search-r3
424 urfave-cli-2393-none-r3
425 packaging-1485-none-r1
426 packaging-1494-none-r3
427 click-3818-none-r1
428 lo-925-search-r2
429 attrs-1571-none-r2
430 click-3818-due-r3
431 packaging-1457-due-r2
432 click-3902-due-r1
433 packaging-1462-none-r2
434 packaging-1473-none-r2
435 urfave-cli-2429-none-r3
436 click-3860-search-r1
437 werkzeug-3327-none-r1
438 urfave-cli-2474-due-r3
439 click-3704-none-r3
440 packaging-1477-none-r1
441 validator-1224-none-r3
442 lo-923-due-r2
443 packaging-1462-search-r3
444 packaging-1477-due-r2
445 click-3884-none-r1
446 chi-1148-none-r3
447 click-3878-none-r1
448 click-3637-none-r3
449 werkzeug-3298-search-r3
450 urfave-cli-2493-due-r2
451 lo-925-search-r1
452 click-3884-due-r1
453 lo-924-search-r2
454 click-3818-none-r2
455 urfave-cli-2465-due-r2
456 lo-928-due-r3
457 urfave-cli-2449-none-r2
458 lo-925-search-r3
459 chi-1214-due-r3
460 urfave-cli-2393-due-r1
461 click-3878-due-r2
462 urfave-cli-2501-due-r3
463 packaging-1473-search-r2
464 urfave-cli-2449-search-r2
465 validator-1697-search-r2
466 more-itertools-1116-none-r2
467 chi-1214-search-r1
468 urfave-cli-2493-none-r3
469 packaging-1475-due-r3
470 urfave-cli-2421-due-r3
471 more-itertools-1116-search-r3
472 urfave-cli-2414-search-r2
473 urfave-cli-2468-search-r2
474 more-itertools-1248-none-r1
475 packaging-1485-search-r1
476 lo-928-search-r2
477 packaging-1494-search-r3
478 lo-924-search-r3
479 more-itertools-1211-search-r1
480 urfave-cli-2414-none-r1
481 werkzeug-3273-none-r3
482 werkzeug-3298-due-r1
483 attrs-1571-search-r1
484 chi-1195-none-r2
485 urfave-cli-2449-search-r3
486 packaging-1485-due-r2
487 click-3884-none-r3
488 packaging-1548-search-r1
489 lo-925-due-r3
490 validator-1616-due-r1
491 urfave-cli-2501-none-r1
492 werkzeug-3325-search-r2
493 urfave-cli-2421-none-r1
494 chi-1148-due-r1
495 click-3860-none-r3
496 werkzeug-3288-search-r3
497 werkzeug-3336-search-r2
498 packaging-1306-due-r2
499 urfave-cli-2421-none-r3
500 click-3704-none-r1
501 urfave-cli-2412-none-r2
502 click-3777-search-r1
503 lo-923-search-r3
504 urfave-cli-2421-search-r3
505 urfave-cli-2493-search-r1
506 packaging-1548-due-r2
507 attrs-1592-due-r3
508 click-3818-none-r3
509 more-itertools-1211-due-r1
510 lo-923-none-r3
511 urfave-cli-2414-due-r3
512 urfave-cli-2227-none-r3
513 chi-1195-search-r3
514 urfave-cli-2386-due-r1
515 urfave-cli-2460-due-r2
516 click-3878-due-r1
517 more-itertools-1116-none-r1
518 urfave-cli-2393-none-r1
519 chi-1195-due-r2
520 click-3777-search-r2
521 packaging-1460-search-r1
522 werkzeug-3325-due-r2
523 packaging-1477-search-r1
524 packaging-1306-search-r1
525 packaging-1457-search-r3
526 urfave-cli-2497-search-r3
527 packaging-1460-search-r3
528 click-3777-none-r3
529 packaging-1460-due-r2
530 click-3902-search-r1
531 packaging-1306-due-r1
532 urfave-cli-2386-none-r2
533 validator-1616-due-r2
534 click-3884-due-r3
535 werkzeug-3273-search-r1
536 urfave-cli-2227-search-r2
537 werkzeug-3336-search-r3
538 validator-1649-search-r1
539 packaging-1485-search-r2
540 attrs-1592-search-r3
541 click-3902-search-r2
542 click-3884-search-r3
543 urfave-cli-2493-none-r1
544 urfave-cli-2474-search-r3
545 chi-1185-due-r2
546 urfave-cli-2460-none-r1
547 attrs-1571-none-r1
548 lo-924-due-r3
549 more-itertools-1248-search-r3
550 validator-1616-due-r3
551 werkzeug-3327-search-r1
552 urfave-cli-2386-none-r1
553 urfave-cli-2421-search-r2
554 attrs-1571-due-r3
555 click-3777-search-r3
556 packaging-1460-none-r1
557 lo-924-none-r2
```
