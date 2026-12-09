"use strict";
const byId = id => document.getElementById(id);

async function api(path, options = {}) {
    const res = await fetch(path, { credentials: "same-origin", ...options });
    if (!res.ok) throw new Error((await res.text()).trim() || `HTTP ${res.status}`);
    return res.json();
}

const PAYMENT_LABELS = { unpaid: "未決済", paid: "決済済み", refunded: "返金済み", refund_failed: "返金失敗" };

async function postAdmin(path, body) {
    return api(path, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body)
    });
}

function addAction(td, label, className, path, body, confirmText, doneText) {
    const btn = document.createElement("button");
    btn.type = "button";
    if (className) btn.className = className;
    btn.textContent = label;
    btn.addEventListener("click", async () => {
        if (!confirm(confirmText)) return;
        btn.disabled = true;
        try {
            await postAdmin(path, body);
            await load();
            byId("message").textContent = doneText;
        } catch (e) {
            byId("message").textContent = e.message;
            await load().catch(() => {});
        }
    });
    td.appendChild(btn);
}

async function load() {
    const orders = await api("/api/admin/shipments");
    const tbody = byId("shipments");
    tbody.replaceChildren();

    for (const order of orders) {
        const tr = document.createElement("tr");

        const tdId = document.createElement("td");
        tdId.innerHTML = `<strong>${escapeHtml(order.order_group_id)}</strong><br><small class="muted">ID:${order.id} (${escapeHtml((order.created_at || "").slice(0, 16))})</small>`;
        tr.appendChild(tdId);

        const tdProd = document.createElement("td");
        tdProd.textContent = order.product_name;
        if (order.exchange_target_name) {
            const sub = document.createElement("div");
            sub.style.fontSize = "0.82rem";
            sub.style.color = "#b45309";
            sub.textContent = `⇄ 交換先: ${order.exchange_target_name} (${order.exchange_status})`;
            tdProd.appendChild(sub);
        }
        tr.appendChild(tdProd);

        const tdQty = document.createElement("td");
        tdQty.className = "num";
        tdQty.textContent = String(order.quantity);
        tr.appendChild(tdQty);

        const tdAddr = document.createElement("td");
        tdAddr.style.fontSize = "0.8rem";
        tdAddr.style.maxWidth = "200px";
        tdAddr.style.whiteSpace = "normal";
        tdAddr.textContent = order.shipping_address || "指定なし";
        tr.appendChild(tdAddr);

        const tdStat = document.createElement("td");
        let stHtml = `${PAYMENT_LABELS[order.payment_status] || order.payment_status} / <strong>${escapeHtml(order.shipping_status)}</strong>`;
        if (order.carrier || order.tracking_number) {
            stHtml += `<br><small class="muted">🚚 ${escapeHtml(order.carrier)} ${escapeHtml(order.tracking_number)}</small>`;
        }
        tdStat.innerHTML = stHtml;
        tr.appendChild(tdStat);

        const td = document.createElement("td");
        if (order.payment_status === "paid" && order.shipping_status === "受付") {
            const carrierInput = document.createElement("input");
            carrierInput.type = "text";
            carrierInput.placeholder = "配送業者(例:ヤマト)";
            carrierInput.style.width = "125px";
            carrierInput.style.marginRight = "4px";

            const trackInput = document.createElement("input");
            trackInput.type = "text";
            trackInput.placeholder = "追跡番号";
            trackInput.style.width = "125px";
            trackInput.style.marginRight = "6px";

            const btn = document.createElement("button");
            btn.type = "button";
            btn.textContent = "発送済みにする";
            btn.addEventListener("click", async () => {
                if (!confirm(`注文 ${order.id} を発送済みにしますか？`)) return;
                btn.disabled = true;
                try {
                    await postAdmin("/api/admin/shipments/dispatch", {
                        order_id: order.id,
                        carrier: carrierInput.value,
                        tracking_number: trackInput.value
                    });
                    await load();
                    byId("message").textContent = "発送状態と追跡番号を更新しました。";
                } catch (e) {
                    byId("message").textContent = e.message;
                    btn.disabled = false;
                }
            });
            td.appendChild(carrierInput);
            td.appendChild(trackInput);
            td.appendChild(btn);
        } else if (order.shipping_status === "発送済み") {
            addAction(td, "配達済みにする", "btn-ghost", "/api/admin/shipments/deliver", { order_id: order.id },
                `注文 ${order.id} を配達済みに更新しますか？`, "配達済みに更新しました。");
        } else if (order.shipping_status === "返品申請中") {
            addAction(td, "返品承認・返金", "", "/api/admin/returns/approve", { order_id: order.id },
                `注文 ${order.id} の返品を承認して模擬返金しますか？`, "返品を承認し、返金済みにしました。");
            addAction(td, "返品却下", "btn-ghost", "/api/admin/returns/reject", { order_id: order.id },
                `注文 ${order.id} の返品を却下しますか？`, "返品を却下しました。");
            addAction(td, "返金失敗記録", "btn-danger", "/api/admin/returns/refund-fail", { order_id: order.id },
                `注文 ${order.id} の返金失敗を記録しますか？`, "返金失敗を記録しました。");
        } else if (order.shipping_status === "交換申請中") {
            addAction(td, "交換承認", "", "/api/admin/exchanges/approve", { order_id: order.id },
                `注文 ${order.id} の商品交換を承認しますか？（在庫が自動調整されます）`, "交換を承認しました。");
            addAction(td, "交換却下", "btn-danger", "/api/admin/exchanges/reject", { order_id: order.id },
                `注文 ${order.id} の交換を却下しますか？`, "交換を却下しました。");
        } else {
            td.textContent = "－";
        }
        tr.appendChild(td);
        tbody.appendChild(tr);
    }
}

async function init() {
    try {
        const me = await api("/api/me");
        if (!me.is_admin) throw new Error("管理者権限がありません");
        byId("panel").hidden = false;
        byId("message").textContent = `管理者：${me.username}`;
        await load();
    } catch (e) {
        byId("message").textContent = e.message;
    }
}

function escapeHtml(str) {
    if (!str) return "";
    return String(str).replace(/[&<>"']/g, m => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[m]));
}

byId("reload").addEventListener("click", () => load().catch(e => byId("message").textContent = e.message));
init();