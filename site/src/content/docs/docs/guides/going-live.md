---
title: Going live
description: What live mode can do today, what it cannot do yet, what a live request needs, and what gets a project suspended.
---

Twixt is in early development. Live mode can send email, and verification codes by email. It cannot send SMS or WhatsApp yet. A project can send live from the moment you create it: nobody reviews it first. It starts on a small daily limit, and Twixt [suspends](#suspension) a project whose sending goes wrong.

## What works today

| | Test mode | Live mode |
|---|---|---|
| Verification codes by email | Simulated | Available |
| Verification codes by SMS | Simulated | **Not available yet** |
| Verification codes by WhatsApp | Simulated | **Not available yet** |
| Transactional email | Simulated | Available, from a verified domain |
| Sending domains | Simulated | Available |
| Webhooks and events | Available | Available |

Also not available yet: changing the daily spend limit yourself, replaying webhooks, rotating webhook secrets, and official SDKs or a CLI.

If your product needs to verify phone numbers in production, Twixt cannot do that today. You can build and test the whole flow in test mode.

## What a live request needs

| Requirement | Who does it | If it is missing |
|---|---|---|
| A live key (`sk_live_`) | You, in the dashboard | [`invalid_api_key`](/docs/errors/invalid_api_key/) |
| Live sending not suspended | Nothing, unless Twixt [suspended](#suspension) it | [`project_suspended`](/docs/errors/project_suspended/) |
| Money in the wallet | You, with **Add money** on the dashboard's Wallet page. If the button is not there, a person at Twixt adds it. Some new accounts start with credit | [`insufficient_balance`](/docs/errors/insufficient_balance/) |
| Room in today's spend limit | Resets by itself each day. A new project may spend ₹5 a day | [`daily_spend_limit_reached`](/docs/errors/daily_spend_limit_reached/) |
| A verified domain, to send your own email | You, at your DNS host | [`domain_not_verified`](/docs/errors/domain_not_verified/) |

Verification codes do not need a sending domain. Twixt sends them from its own address, with its own wording.

Read where your project stands with any key, test or live:

```bash
curl https://api.twixt.jacked.dev/v1/balance \
  -H "Authorization: Bearer $TWIXT_API_KEY"
```

```json
{
  "object": "balance",
  "available": { "amount": "0.00", "currency": "INR" },
  "reserved": { "amount": "0.00", "currency": "INR" },
  "daily_spend_limit": { "amount": "5.00", "currency": "INR" },
  "spent_today": { "amount": "0.00", "currency": "INR" },
  "live": true,
  "suspension": null
}
```

`live` is `true` unless the project is suspended. This one can send as soon as its wallet has money.

## Steps

1. **Finish in test mode.** Handle wrong codes, `blocked` and `failed` verifications, bounces, and `429` responses. [Test mode](/docs/guides/test-mode/) lists how to trigger each.
2. **Name the project after your app.** Emailed codes show the name, so people know which app the code is for. See [What the email says](/docs/guides/verification/#what-the-email-says).
3. **Create a live key** in the dashboard and store it on your server.
4. **Add and verify your sending domain** with the live key, if you send your own email. DNS can take hours, so start early. See [Sending domains](/docs/guides/email/#sending-domains).
5. **Create live webhook endpoints.** Test endpoints do not receive live events. Subscribe to `project.suspended`.
6. **Fund the wallet,** unless it already holds credit. See [Adding money](#adding-money).
7. **Check `GET /v1/balance`**: `live` is `true` and `available` is above zero.
8. **Send one real email or code to yourself**, then switch your server to the live key.

## The wallet

The wallet is prepaid, in rupees. One wallet serves the whole project.

- When a live request is accepted, its cost is held: it moves from `available` to `reserved`.
- When the mail provider accepts the message, the hold becomes a charge.
- If the message is never sent, the hold returns to your wallet.

| | Charged for |
|---|---|
| Email | Each recipient, once the mail provider accepts it, whether or not it later bounces. |
| Verification | Each code sent, whether or not it later bounces. A resend is a new message and is charged again. |

A refused request costs nothing. Each email and verification shows its own `cost`. `GET /v1/balance/transactions` lists money added and money charged.

Money Twixt gives you, such as credit for a new account, is listed with the type `credit` and sends the event `balance.credited`. It is spent like any other money in the wallet, and cannot be paid out.

### Adding money

Open **Wallet** in the dashboard and choose **Add money**. If the button is not there, ask Twixt to add it.

- You can add from ₹100 to ₹10,000 at a time, by UPI, card or net banking. Razorpay takes the payment; Twixt never sees your card or bank details.
- Money is usually ready to spend within seconds. If your bank is slow, it is added by itself when the payment is confirmed. Do not pay twice.
- Each addition is listed in `GET /v1/balance/transactions` with the type `top_up`, and sends the [event](/docs/guides/webhooks/) `balance.topped_up` to your live endpoints.
- An API key cannot add money. Only a person signed in to the dashboard can.
- Money you have not spent can be returned to the way you paid. Ask Twixt.

## The daily spend limit

`daily_spend_limit` caps what a project can spend on live messages in a day, including holds. It limits the damage if your sign-up form is abused. A message that would go over it is refused with `daily_spend_limit_reached`. The day resets at midnight India time.

A new project may spend ₹5 a day. You cannot change the limit through the API or the dashboard today; write to Twixt, saying what you send and how much, to have it raised.

## Suspension

Every project's email leaves through the same mail provider, so one project that sends badly lowers delivery for all of them. Twixt checks each project's recent live sending and suspends it, without warning, when:

| `suspension.reason` | What happened | What to fix |
|---|---|---|
| `bounces` | Too many emails reached addresses that do not exist | Check addresses before sending. Do not send to lists you did not collect yourself. |
| `complaints` | Too many recipients marked your email as spam | Send only what a person expects because of something they just did. |
| `unused_codes` | Almost none of the codes you sent were entered | Your sign-up form is probably being used to send codes to strangers. Add a rate limit or a challenge, and send `ip_address`. |
| `payment` | A payment into the wallet was disputed or taken back | Write to Twixt. |
| `manual` | A person at Twixt stopped it | Write to Twixt. |

A few bounces from mistyped addresses do not suspend a project. Keep permanent bounces under 2% and spam complaints under 0.1% of what you send and you are far from the limits.

While a project is suspended:

- Live requests that would send a message are refused with [`project_suspended`](/docs/errors/project_suspended/). Nothing is stored or charged.
- Messages already accepted are still sent.
- Test mode, reading with a live key, and everything in the dashboard keep working. The wallet is untouched.
- `GET /v1/balance` shows `"live": false` and a `suspension` with the `reason` and `suspended_at`.

The events `project.suspended` and `project.resumed` are sent to your live endpoints, with the balance as `data`. Sending is not resumed by itself: fix the cause, then write to Twixt. A resumed project is judged on what it sends from then on.

## Live verifications

- Include `to.email`. A live verification with only a phone number is refused with [`live_mode_unavailable`](/docs/errors/live_mode_unavailable/).
- If you send both, SMS and WhatsApp appear in `attempts` as `skipped` with the reason `channel_unavailable`, and the code goes to the email address. Only the email can appear in `verified_to`.
- Codes are random, differ for every verification, and are never returned by the API.
- Send `ip_address`, so one machine cannot spend your balance on number after number. See [Limits](/docs/guides/verification/#limits).
