---
title: Quickstart
description: Send a verification and check its code in a few minutes, in test mode.
---

By the end of this page you will have verified a phone number through the API. Everything here runs in test mode: no message is sent, nothing is charged, and the code is always `123456`.

## 1. Get a test key

Sign in to the Twixt dashboard and open **API keys** in test mode. Create a key and copy it. The key is shown once; Twixt stores only a hash of it.

A test key starts with `sk_test_`. Keep it on your server, never in a browser or a mobile app.

```bash
export TWIXT_API_KEY="sk_test_..."
```

Confirm that it works:

```bash
curl https://api.twixt.jacked.dev/v1/whoami \
  -H "Authorization: Bearer $TWIXT_API_KEY"
```

```json
{
  "object": "identity",
  "project_id": "proj_xtgmmtcavmksxcszjthg3n24",
  "organization_id": "org_a5584rgq2gjc5q9hzw7g42s4",
  "key_id": "key_kh1n67jh4d65zax2ccg6v7es",
  "mode": "test"
}
```

## 2. Send a code

```bash
curl https://api.twixt.jacked.dev/v1/verifications \
  -H "Authorization: Bearer $TWIXT_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"to": {"phone_number": "+919876543210"}}'
```

The response is `201` with the new verification. Keep its `id`.

```json
{
  "id": "ver_7k2m9q4x8r1t5w3y6z0b2c4d",
  "object": "verification",
  "mode": "test",
  "status": "pending",
  "reason": null,
  "to": { "phone_number": "+919876543210" },
  "channels": ["sms"],
  "code_length": 6,
  "verified_to": null,
  "verified_channel": null,
  "checks": { "failed": 0, "remaining": 5 },
  "attempts": [
    {
      "id": "att_2b3c4d5e6f7g8h9j0k1m2n3p",
      "object": "verification_attempt",
      "channel": "sms",
      "status": "delivered",
      "reason": null,
      "cost": { "amount": "0.00", "currency": "INR" },
      "sent_at": "2026-12-24T09:30:01.204Z",
      "delivered_at": "2026-12-24T09:30:01.204Z",
      "created_at": "2026-12-24T09:30:01.204Z"
    }
  ],
  "cost": { "amount": "0.00", "currency": "INR" },
  "metadata": {},
  "resend_available_at": "2026-12-24T09:30:31.204Z",
  "expires_at": "2026-12-24T09:40:00.911Z",
  "verified_at": null,
  "created_at": "2026-12-24T09:30:00.911Z",
  "updated_at": "2026-12-24T09:30:01.204Z"
}
```

The SMS is simulated. The code is never part of a response.

## 3. Check the code

Use the `id` from step 2:

```bash
curl https://api.twixt.jacked.dev/v1/verifications/ver_7k2m9q4x8r1t5w3y6z0b2c4d/check \
  -H "Authorization: Bearer $TWIXT_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"code": "123456"}'
```

The response, with the verification shortened:

```json
{
  "object": "verification_check",
  "valid": true,
  "reason": null,
  "attempts_remaining": 0,
  "verification": {
    "id": "ver_7k2m9q4x8r1t5w3y6z0b2c4d",
    "object": "verification",
    "status": "verified",
    "verified_to": { "phone_number": "+919876543210" },
    "verified_channel": "sms"
  }
}
```

The user is verified when `valid` is `true`. Read the proven address from `verification.verified_to`, not from what the browser sent you.

## 4. Try a wrong code

A wrong code is a normal answer, not an error. Start a new verification, then check `000000`. The response is still `200`:

```json
{
  "object": "verification_check",
  "valid": false,
  "reason": "incorrect_code",
  "attempts_remaining": 4,
  "verification": {
    "id": "ver_7k2m9q4x8r1t5w3y6z0b2c4d",
    "object": "verification",
    "status": "pending"
  }
}
```

Always branch on `valid`. An HTTP `200` alone does not mean the code was right.

## Next steps

- [How verification works](/docs/guides/verification/): channels, fallback, resending and limits.
- [Test mode](/docs/guides/test-mode/): numbers and addresses that rehearse failures.
- [Webhooks](/docs/guides/webhooks/): be told when something happens.
- [Going live](/docs/guides/going-live/): what works in live mode today and what does not.
- [API reference](/docs/api/): every endpoint and field.
