let paymentOrderIds = [];
let paymentFromCart = false;
let baseSubtotal = 0;
let currentFinalAmount = 0;
let appliedCouponCode = "";

document.addEventListener("DOMContentLoaded", async () => {
    const params = new URLSearchParams(window.location.search);
    const raw = params.get("orders") || "";
    paymentFromCart = params.get("cart") === "1";
    const ids = raw.split(",");
    const payBtn = document.getElementById("pay-btn");
    payBtn.disabled = true;

    if (!raw || ids.some(id => !/^[1-9]\d*$/.test(id))) {
        document.getElementById("amount-display").innerText = "注文IDが不正です。";
        return;
    }
    paymentOrderIds = ids.map(Number);

    try {
        const response = await fetch("/api/orders", { cache: "no-store" });
        if (!response.ok) throw new Error("注文情報を取得できません。");
        const orders = await response.json();
        let total = 0;
        for (const id of paymentOrderIds) {
            const order = orders.find(o => o.id === id);
            if (!order) throw new Error("対象の注文が見つかりません。");
            total += order.price * order.quantity;
        }
        baseSubtotal = total;
        currentFinalAmount = total;
        document.getElementById("subtotal-display").innerText = `小計：¥${baseSubtotal.toLocaleString()}`;
        document.getElementById("amount-display").innerText = `支払金額：¥${currentFinalAmount.toLocaleString()}`;
        updateQrBox();
        payBtn.disabled = false;
    } catch (error) {
        document.getElementById("amount-display").innerText = error.message;
    }

    document.querySelectorAll('input[name="method"]').forEach(radio => {
        radio.addEventListener("change", updateQrBox);
    });
    document.getElementById("apply-coupon-btn").addEventListener("click", applyCoupon);
    document.getElementById("payment-form").addEventListener("submit", executePayment);
});

function updateQrBox() {
    const selected = document.querySelector('input[name="method"]:checked');
    const qrBox = document.getElementById("qr-box");
    if (!selected || selected.value !== "qr") {
        qrBox.hidden = true;
        return;
    }
    qrBox.hidden = false;
    const barcodeData = `PAY-${paymentOrderIds.join("-")}-${currentFinalAmount}`;
    document.getElementById("qr-image").src =
        `https://bwipjs-api.metafloor.com/?bcid=code128&text=${encodeURIComponent(barcodeData)}&scale=2&height=12&includetext`;
    document.getElementById("qr-amount-text").innerText =
        `決済金額: ¥${currentFinalAmount.toLocaleString()}`;
}

async function applyCoupon() {
    const code = document.getElementById("coupon-code").value.trim();
    const msgEl = document.getElementById("coupon-msg");
    if (!code) {
        appliedCouponCode = "";
        currentFinalAmount = baseSubtotal;
        document.getElementById("discount-display").innerText = "";
        document.getElementById("amount-display").innerText = `支払金額：¥${currentFinalAmount.toLocaleString()}`;
        msgEl.innerText = "";
        updateQrBox();
        return;
    }
    try {
        const res = await fetch("/api/coupons/validate", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ code: code, subtotal: baseSubtotal })
        });
        if (!res.ok) {
            throw new Error((await res.text()).trim() || "クーポンを適用できません");
        }
        const data = await res.json();
        appliedCouponCode = data.code;
        currentFinalAmount = data.final_amount;
        document.getElementById("discount-display").innerText = `クーポン割引（${data.code}）：-¥${data.discount_amount.toLocaleString()}`;
        document.getElementById("amount-display").innerText = `支払金額：¥${currentFinalAmount.toLocaleString()}`;
        msgEl.style.color = "#2e7d32";
        msgEl.innerText = "クーポンが適用されました。";
        updateQrBox();
    } catch (err) {
        appliedCouponCode = "";
        currentFinalAmount = baseSubtotal;
        document.getElementById("discount-display").innerText = "";
        document.getElementById("amount-display").innerText = `支払金額：¥${currentFinalAmount.toLocaleString()}`;
        msgEl.style.color = "#b91c1c";
        msgEl.innerText = err.message;
        updateQrBox();
    }
}

async function executePayment(event) {
    event.preventDefault();
    const payBtn = document.getElementById("pay-btn");
    const method = document.querySelector('input[name="method"]:checked');
    if (!method) { alert("支払方法を選択してください。"); return; }
    payBtn.disabled = true;

    try {
        const response = await fetch("/api/payments", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
                order_ids: paymentOrderIds,
                method: method.value,
                coupon_code: appliedCouponCode
            })
        });
        if (!response.ok) {
            const text = (await response.text()).trim();
            throw new Error(text || "決済処理に失敗しました。");
        }
        if (paymentFromCart) {
            localStorage.removeItem("cart");
            await fetch("/api/cart", { method: "DELETE" });
        }
        window.location.href = "orders.html?done=1";
    } catch (error) {
        alert(error.message);
        payBtn.disabled = false;
    }
}