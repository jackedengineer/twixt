// Stands in for Razorpay's API in the browser tests. It creates orders and
// reports them paid when told to:
//
//   node scripts/fake-razorpay.mjs [port]
//   POST /pay/<order_id>      the order is now paid
//   POST /mode/<down|up>      whether /v1 answers at all
import { createServer } from "node:http";

const port = Number(process.argv[2] ?? 8082);
const orders = new Map();
let down = false;
let next = 1;

createServer(async (req, res) => {
  let body = "";
  for await (const chunk of req) body += chunk;
  const answer = (status, value) => {
    res.writeHead(status, { "Content-Type": "application/json" });
    res.end(JSON.stringify(value));
  };
  const [, area, name, id, sub] = req.url.split("/");
  if (area === "health") return answer(200, {});
  if (area === "mode") {
    down = name === "down";
    return answer(200, {});
  }
  if (area === "pay") {
    const order = orders.get(name);
    order.payments.push({ id: `pay_${name}`, order_id: name, amount: order.amount, amount_refunded: 0, currency: "INR", status: "captured" });
    return answer(200, {});
  }
  if (down) return answer(502, {});
  if (name === "orders" && req.method === "POST") {
    const order = { id: `order_${Date.now()}${next++}`, amount: JSON.parse(body).amount, payments: [] };
    orders.set(order.id, order);
    return answer(200, { id: order.id, amount: order.amount, status: "created" });
  }
  if (name === "orders" && sub === "payments" && orders.has(id)) return answer(200, { items: orders.get(id).payments });
  return answer(404, {});
}).listen(port, () => console.log(`fake Razorpay on http://localhost:${port}`));
