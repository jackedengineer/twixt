---
title: Going live
description: What live mode can do today, what it cannot do yet, and what your project needs before it can send.
---

Twixt is in early development. Live mode can send email, and verification codes by email. It cannot send SMS or WhatsApp yet. A person at Twixt approves each project; there is no self-service form for that.

## What works today

| | Test mode | Live mode |
|---|---|---|
| Verification codes by email | Simulated | Available to approved projects |
| Verification codes by SMS | Simulated | **Not available yet** |
| Verification codes by WhatsApp | Simulated | **Not available yet** |
| Transactional email | Simulated | Available to approved projects |
| Sending domains | Simulated | Available |
| Webhooks and events | Available | Available |

Also not available yet: changing the daily spend limit yourself, replaying webhooks, rotating webhook secrets, and official SDKs or a CLI.

If your product needs to verify phone numbers in production, Twixt cannot do that today. You can build and test the whole flow in test mode.

## What a live request needs

| Requirement | Who does it | If it is missing |
|---|---|---|
| A live key (`sk_live_`) | You, in the dashboard | [`invalid_api_key`](/docs/errors/invalid_api_key/) |
| Approval of the project | **A person at Twixt** | [`project_not_live`](/docs/errors/project_not_live/) |
| Money in the wallet | You, with **Add money** on the dashboard's Wallet page. If the button is not there for an approved project, a person at Twixt adds it | [`insufficient_balance`](/docs/errors/insufficient_balance/) |
| Room in today's spend limit | Resets by itself each day | [`daily_spend_limit_reached`](/docs/errors/daily_spend_limit_reached/) |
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
  "daily_spend_limit": { "amount": "500.00", "currency": "INR" },
  "spent_today": { "amount": "0.00", "currency": "INR" },
  "live": false
}
```

`live` is `true` once the project is approved.

## Steps

1. **Finish in test mode.** Handle wrong codes, `blocked` and `failed` verifications, bounces, and `429` responses. [Test mode](/docs/guides/test-mode/) lists how to trigger each.
2. **Name the project after your app.** Emailed codes show the name, so people know which app the code is for. See [What the email says](/docs/guides/verification/#what-the-email-says).
3. **Create a live key** in the dashboard and store it on your server. You can do this before approval.
4. **Add and verify your sending domain** with the live key, if you send your own email. DNS can take hours, so start early. You can do this before approval. See [Sending domains](/docs/guides/email/#sending-domains).
5. **Create live webhook endpoints.** Test endpoints do not receive live events.
6. **Get the project approved.** A person at Twixt does this.
7. **Fund the wallet.** See [Adding money](#adding-money).
8. **Check `GET /v1/balance`**: `live` is `true` and `available` is above zero.
9. **Send one real email or code to yourself**, then switch your server to the live key.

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

### Adding money

Once the project is approved, open **Wallet** in the dashboard and choose **Add money**. If the button is not there, ask Twixt to add it.

- You can add from ₹100 to ₹10,000 at a time, by UPI, card or net banking. Razorpay takes the payment; Twixt never sees your card or bank details.
- Money is usually ready to spend within seconds. If your bank is slow, it is added by itself when the payment is confirmed. Do not pay twice.
- Each addition is listed in `GET /v1/balance/transactions` with the type `top_up`, and sends the [event](/docs/guides/webhooks/) `balance.topped_up` to your live endpoints.
- An API key cannot add money. Only a person signed in to the dashboard can.
- Money you have not spent can be returned to the way you paid. Ask Twixt.

## The daily spend limit

`daily_spend_limit` caps what a project can spend on live messages in a day, including holds. It limits the damage if your sign-up form is abused. A message that would go over it is refused with `daily_spend_limit_reached`. The day resets at midnight India time.

You cannot change the limit through the API or the dashboard today.

## Live verifications

- Include `to.email`. A live verification with only a phone number is refused with [`live_mode_unavailable`](/docs/errors/live_mode_unavailable/).
- If you send both, SMS and WhatsApp appear in `attempts` as `skipped` with the reason `channel_unavailable`, and the code goes to the email address. Only the email can appear in `verified_to`.
- Codes are random, differ for every verification, and are never returned by the API.
- Send `ip_address`, so one machine cannot spend your balance on number after number. See [Limits](/docs/guides/verification/#limits).
