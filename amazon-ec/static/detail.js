let currentProduct = null;
let isWishlisted = false;

document.addEventListener("DOMContentLoaded", () => {
    const urlParams = new URLSearchParams(window.location.search);
    const productId = urlParams.get("id");

    if (!productId) {
        alert("商品IDが指定されていません。");
        window.location.href = "index.html";
        return;
    }

    fetch(`/api/product?id=${productId}`)
        .then(response => {
            if (!response.ok) throw new Error("商品情報の取得に失敗しました。");
            return response.json();
        })
        .then(async product => {
            currentProduct = product;
            saveRecentlyViewed(product);

            document.getElementById("product-name").innerText = product.name;

            const catEl = document.getElementById("product-category");
            if (product.category) {
                catEl.textContent = product.category;
                catEl.hidden = false;
            }
            document.getElementById("product-description").textContent = product.description || "";

            const images = (product.images && product.images.length) ? product.images : (product.image ? [product.image] : []);
            if (images.length > 0) {
                const mainImgBox = document.getElementById("product-image");
                const mainImg = document.createElement("img");
                mainImg.className = "product-img";
                mainImg.src = images[0];
                mainImg.alt = product.name;
                mainImgBox.appendChild(mainImg);
                document.getElementById("product-detail").classList.add("has-image");

                if (images.length > 1) {
                    const thumbsBox = document.getElementById("product-thumbs");
                    images.forEach((src, idx) => {
                        const thumb = document.createElement("img");
                        thumb.src = src;
                        thumb.alt = `${product.name} 画像${idx + 1}`;
                        thumb.className = idx === 0 ? "detail-thumb active" : "detail-thumb";
                        thumb.addEventListener("click", () => {
                            mainImg.src = src;
                            thumbsBox.querySelectorAll(".detail-thumb").forEach(t => t.classList.remove("active"));
                            thumb.classList.add("active");
                        });
                        thumbsBox.appendChild(thumb);
                    });
                }
            }

            document.getElementById("product-price").innerText = `¥${product.price.toLocaleString()}`;

            const stockEl = document.getElementById("product-stock");
            stockEl.innerText = product.stock > 0 ? `在庫: ${product.stock}個` : "在庫なし";
            stockEl.classList.toggle("out-of-stock", !(product.stock > 0));
            if (!(product.stock > 0)) {
                document.getElementById("order-btn").disabled = true;
                document.getElementById("add-to-cart-btn").disabled = true;
                document.getElementById("quantity").disabled = true;
            }

            document.getElementById("order-btn").onclick = () => orderDetailProduct(product.id);
            document.getElementById("add-to-cart-btn").onclick = () => addToCart();
            document.getElementById("review-form").addEventListener("submit", submitReview);

            await Promise.all([
                initWishlistButton(product.id),
                loadAddressesForSelect(),
                loadReviews(product.id),
                loadRelatedProducts(product.id)
            ]);
        })
        .catch(error => {
            console.error(error);
            alert("商品の読み込みに失敗しました。");
        });
});

async function loadAddressesForSelect() {
    const sel = document.getElementById("detail-address-select");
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

async function loadReviews(productId) {
    try {
        const res = await fetch(`/api/reviews?product_id=${productId}`);
        if (!res.ok) return;
        const data = await res.json();
        const summary = data.count > 0
            ? `平均評価: ★ ${data.avg_rating.toFixed(1)} / 5.0（${data.count}件のレビュー）`
            : "まだレビューはありません。";
        document.getElementById("detail-rating-summary").textContent = summary;
        document.getElementById("review-overall").textContent = summary;

        const form = document.getElementById("review-form");
        const note = document.getElementById("review-note");
        if (data.can_review) {
            form.hidden = false;
            note.textContent = "※この商品を購入・決済済みのため、レビューを投稿・編集できます（1人1件）。";
            const mine = (data.reviews || []).find(r => r.is_mine);
            if (mine) {
                document.getElementById("review-rating").value = String(mine.rating);
                document.getElementById("review-comment").value = mine.comment;
            }
        } else {
            form.hidden = true;
            note.textContent = "※この商品を決済済みの購入者のみレビューを投稿できます。";
        }

        const listDiv = document.getElementById("reviews-list");
        listDiv.innerHTML = "";
        (data.reviews || []).forEach(r => {
            const item = document.createElement("div");
            item.className = "review-item";
            const stars = "★".repeat(r.rating) + "☆".repeat(5 - r.rating);
            item.innerHTML = `
                <div class="review-head">
                    <strong>${escapeHtml(r.username)}</strong>
                    <span class="review-stars">${stars}</span>
                    <span class="muted">${escapeHtml((r.updated_at || "").slice(0, 16))}</span>
                </div>
                <p class="review-body">${escapeHtml(r.comment || "（コメントなし）")}</p>
            `;
            listDiv.appendChild(item);
        });
    } catch {}
}

async function submitReview(e) {
    e.preventDefault();
    if (!currentProduct) return;
    const rating = parseInt(document.getElementById("review-rating").value, 10);
    const comment = document.getElementById("review-comment").value;
    try {
        const res = await fetch("/api/reviews", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ product_id: currentProduct.id, rating, comment })
        });
        if (!res.ok) throw new Error(await res.text());
        alert("レビューを保存しました。");
        await loadReviews(currentProduct.id);
    } catch (err) {
        alert(err.message || "レビュー投稿に失敗しました。");
    }
}

async function loadRelatedProducts(productId) {
    try {
        const res = await fetch(`/api/related?id=${productId}`);
        if (!res.ok) return;
        const items = await res.json();
        const section = document.getElementById("related-section");
        const list = document.getElementById("related-list");
        if (!items.length) {
            section.hidden = true;
            return;
        }
        section.hidden = false;
        list.innerHTML = "";
        items.forEach(item => {
            const card = document.createElement("a");
            card.href = `detail.html?id=${item.id}`;
            card.className = "recent-card";
            card.innerHTML = `
                ${item.image ? `<img src="${escapeHtml(item.image)}" alt="${escapeHtml(item.name)}">` : `<div class="recent-no-img">🛍️</div>`}
                <div class="recent-name">${escapeHtml(item.name)}</div>
                <div class="recent-price">¥${Number(item.price).toLocaleString()}</div>
            `;
            list.appendChild(card);
        });
    } catch {}
}

function saveRecentlyViewed(product) {
    let recent = JSON.parse(localStorage.getItem("recently_viewed") || "[]");
    recent = recent.filter(item => item.id !== product.id);
    recent.unshift({
        id: product.id,
        name: product.name,
        price: product.price,
        image: product.image || ""
    });
    if (recent.length > 5) recent = recent.slice(0, 5);
    localStorage.setItem("recently_viewed", JSON.stringify(recent));
}

async function initWishlistButton(productId) {
    const btn = document.getElementById("wishlist-btn");
    try {
        const res = await fetch("/api/wishlist");
        if (res.ok) {
            const data = await res.json();
            isWishlisted = (data.product_ids || []).includes(productId);
        }
    } catch {
        isWishlisted = false;
    }
    updateWishlistBtnUI();
    btn.addEventListener("click", async () => {
        try {
            if (isWishlisted) {
                const res = await fetch(`/api/wishlist?product_id=${productId}`, { method: "DELETE" });
                if (res.status === 401) { window.location.href = "login.html"; return; }
                if (!res.ok) throw new Error(await res.text());
                isWishlisted = false;
            } else {
                const res = await fetch("/api/wishlist", {
                    method: "POST",
                    headers: { "Content-Type": "application/json" },
                    body: JSON.stringify({ product_id: productId })
                });
                if (res.status === 401) { window.location.href = "login.html"; return; }
                if (!res.ok) throw new Error(await res.text());
                isWishlisted = true;
            }
            updateWishlistBtnUI();
        } catch (err) {
            alert(err.message || "ほしい物リストの更新に失敗しました。");
        }
    });
}

function updateWishlistBtnUI() {
    const btn = document.getElementById("wishlist-btn");
    btn.classList.toggle("wished", isWishlisted);
    btn.textContent = isWishlisted ? "❤️ ほしい物リスト保存済み" : "🤍 ほしい物リストに追加";
}

// 13. アカウントごとのSQLiteカートに追加（未ログイン時はlocalStorageにも保存）
async function addToCart() {
    if (!currentProduct) return;
    const quantity = parseInt(document.getElementById("quantity").value, 10);
    if (isNaN(quantity) || quantity <= 0) {
        alert("正当な数量を入力してください。");
        return;
    }

    try {
        const res = await fetch("/api/cart", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ product_id: currentProduct.id, quantity: quantity, set_exact: false })
        });
        if (!res.ok) {
            // フォールバック：localStorage保存
            let cart = JSON.parse(localStorage.getItem("cart")) || [];
            const idx = cart.findIndex(item => item.id === currentProduct.id);
            if (idx !== -1) cart[idx].quantity += quantity;
            else cart.push({ id: currentProduct.id, name: currentProduct.name, price: currentProduct.price, quantity });
            localStorage.setItem("cart", JSON.stringify(cart));
        }
        const msgDiv = document.getElementById("message");
        msgDiv.innerText = "カートに追加しました";
        msgDiv.style.display = "block";
        setTimeout(() => { msgDiv.style.display = "none"; }, 3000);
    } catch {
        alert("カート追加に失敗しました。");
    }
}

function orderDetailProduct(productId) {
    const quantity = parseInt(document.getElementById("quantity").value, 10);
    const addressId = parseInt(document.getElementById("detail-address-select").value, 10) || 0;
    if (isNaN(quantity) || quantity <= 0) {
        alert("正当な数量を入力してください。");
        return;
    }
    fetch("/api/orders", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ product_id: productId, quantity: quantity, address_id: addressId })
    })
    .then(async response => {
        if (!response.ok) {
            const text = (await response.text()).trim();
            throw new Error(text || "注文処理に失敗しました。");
        }
        return response.json();
    })
    .then(data => {
        if (!Number.isSafeInteger(data.id) || data.id <= 0) throw new Error("注文IDを取得できませんでした。");
        window.location.href = `payment.html?orders=${data.id}`;
    })
    .catch(error => {
        alert(error.message || "注文に失敗しました。");
    });
}

function escapeHtml(str) {
    if (!str) return "";
    return str.replace(/[&<>"']/g, m => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[m]));
}