let serverCart = [];

document.addEventListener("DOMContentLoaded", async () => {
    await syncAndLoadCart();
    await loadCartAddresses();
    const checkoutBtn = document.getElementById("checkout-btn");
    if (checkoutBtn) {
        checkoutBtn.onclick = () => checkoutCart();
    }
});

// ブラウザー内カートの引き継ぎ（SQLiteへ統合してlocalStorageをクリア）
async function syncAndLoadCart() {
    const localCart = JSON.parse(localStorage.getItem("cart") || "[]");
    if (localCart.length > 0) {
        try {
            const mergeRes = await fetch("/api/cart/merge", {
                method: "POST",
                headers: { "Content-Type": "application/json" },
                body: JSON.stringify({ items: localCart })
            });
            if (mergeRes.ok) {
                localStorage.removeItem("cart");
            }
        } catch {}
    }
    try {
        const res = await fetch("/api/cart");
        if (res.ok) {
            serverCart = await res.json();
        } else {
            serverCart = JSON.parse(localStorage.getItem("cart") || "[]");
        }
    } catch {
        serverCart = JSON.parse(localStorage.getItem("cart") || "[]");
    }
    displayCart();
}

async function loadCartAddresses() {
    const sel = document.getElementById("cart-address-select");
    try {
        const res = await fetch("/api/addresses");
        if (!res.ok) return;
        const list = await res.json();
        list.forEach(a => {
            const opt = document.createElement("option");
            opt.value = a.id;
            opt.textContent = `[${a.label}] 〒${a.postal_code} ${a.address_line} (${a.recipient})`;
            sel.appendChild(opt);
        });
    } catch {}
}

function displayCart() {
    const cartItemsTbody = document.getElementById("cart-items");
    const cartTotalHeader = document.getElementById("cart-total");
    cartItemsTbody.innerHTML = "";

    if (!serverCart.length) {
        cartItemsTbody.innerHTML = `
            <tr>
                <td colspan="5" style="text-align: center;">カートに商品が入っていません。</td>
            </tr>
        `;
        cartTotalHeader.innerText = "合計: ¥0";
        return;
    }

    let total = 0;
    serverCart.forEach((item) => {
        const subtotal = item.price * item.quantity;
        total += subtotal;
        const row = document.createElement("tr");
        row.innerHTML = `
            <td><a href="detail.html?id=${item.id}">${escapeHtml(item.name)}</a></td>
            <td style="text-align: right;">¥${item.price.toLocaleString()}</td>
            <td style="text-align: center;">
                <input type="number" class="cart-qty-input" value="${item.quantity}" min="1" max="999" onchange="updateCartQuantity(${item.id}, this.value)">
            </td>
            <td style="text-align: right;">¥${subtotal.toLocaleString()}</td>
            <td style="text-align: center;">
                <button type="button" class="btn-sm btn-danger" onclick="removeCartItem(${item.id})">削除</button>
            </td>
        `;
        cartItemsTbody.appendChild(row);
    });

    cartTotalHeader.innerText = `合計: ¥${total.toLocaleString()}`;
}

async function updateCartQuantity(productId, rawValue) {
    const qty = parseInt(rawValue, 10);
    if (isNaN(qty) || qty <= 0) {
        alert("数量は1以上で入力してください。");
        displayCart();
        return;
    }
    const res = await fetch("/api/cart", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ product_id: productId, quantity: qty, set_exact: true })
    });
    if (res.ok) {
        await syncAndLoadCart();
    }
}

async function removeCartItem(productId) {
    const res = await fetch(`/api/cart?product_id=${productId}`, { method: "DELETE" });
    if (res.ok) {
        await syncAndLoadCart();
    }
}

// 19. 複数商品を1つの注文番号にまとめて同じトランザクションで注文
async function checkoutCart() {
    if (!serverCart.length) {
        alert("カートが空です。");
        return;
    }
    const addressId = parseInt(document.getElementById("cart-address-select").value, 10) || 0;
    const checkoutBtn = document.getElementById("checkout-btn");
    checkoutBtn.disabled = true;

    try {
        const items = serverCart.map(it => ({ product_id: it.id, quantity: it.quantity }));
        const response = await fetch("/api/orders/batch", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ items: items, address_id: addressId })
        });
        if (!response.ok) {
            const text = (await response.text()).trim();
            throw new Error(text || "注文登録に失敗しました。");
        }
        const data = await response.json();
        const ids = data.order_ids || [];
        if (!ids.length) throw new Error("注文ID取得失敗");
        window.location.href = `payment.html?orders=${ids.join(",")}&cart=1`;
    } catch (error) {
        const msgDiv = document.getElementById("message");
        if (msgDiv) {
            msgDiv.innerText = error.message || "注文処理中にエラーが発生しました。";
            msgDiv.style.display = "block";
            msgDiv.style.backgroundColor = "#fef2f2";
            msgDiv.style.color = "#b91c1c";
            msgDiv.style.borderLeftColor = "#dc2626";
        }
        checkoutBtn.disabled = false;
    }
}

function escapeHtml(str) {
    if (!str) return "";
    return str.replace(/[&<>"']/g, m => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[m]));
}