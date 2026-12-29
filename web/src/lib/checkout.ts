// Razorpay's payment window. Its script comes from Razorpay, as it requires,
// and is loaded only by someone about to pay: nobody else's browser ever
// contacts it.
import { ApiError, type TopUp } from "./api";

interface Options {
  key: string;
  order_id: string;
  amount: number;
  currency: string;
  name: string;
  description: string;
  prefill: { email: string };
  theme: { color: string };
  handler: () => void;
  modal: { ondismiss: () => void; confirm_close: boolean };
}

declare global {
  interface Window {
    Razorpay?: new (options: Options) => { open: () => void };
  }
}

const SCRIPT = "https://checkout.razorpay.com/v1/checkout.js";
let loading: Promise<void> | undefined;

/** Loads the payment window's script, once. A failure can be tried again. */
export function loadCheckout(): Promise<void> {
  if (window.Razorpay) return Promise.resolve();
  loading ??= new Promise<void>((resolve, reject) => {
    const script = document.createElement("script");
    script.src = SCRIPT;
    script.onload = () => resolve();
    script.onerror = () => {
      script.remove();
      loading = undefined;
      reject(
        new ApiError(0, "checkout_blocked", "The payment window could not load.", "Check your connection, and allow razorpay.com if you use a content blocker. Nothing was charged.", ""),
      );
    };
    document.head.append(script);
  });
  return loading;
}

/**
 * Opens the payment window and resolves when it closes: true if it reported
 * a payment. That is a hint, not proof; only the API knows whether the money
 * arrived.
 */
export function pay(checkout: NonNullable<TopUp["checkout"]>, email: string): Promise<boolean> {
  return new Promise((resolve) => {
    new window.Razorpay!({
      key: checkout.key_id,
      order_id: checkout.order_id,
      amount: checkout.amount_paise,
      currency: checkout.currency,
      name: "Twixt",
      description: "Add money to your wallet",
      prefill: { email },
      theme: { color: "#0f766e" }, // the light accent: the window is always light
      handler: () => resolve(true),
      modal: { ondismiss: () => resolve(false), confirm_close: true },
    }).open();
  });
}
