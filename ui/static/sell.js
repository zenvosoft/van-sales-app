"use strict";
// Adds up the invoice while the driver types. The server calculates it again.
(() => {
  const form = document.querySelector("[data-sell]");
  if (!form) return;
  const shown = form.querySelector("[data-total]");
  const add = () => {
    let total = 0;
    form.querySelectorAll("[data-price]").forEach((row) => {
      const qty = Math.max(0, parseInt(row.querySelector("[data-qty]").value, 10) || 0);
      const field = row.querySelector("[data-discount]");
      const discount = field ? Math.round((parseFloat(field.value) || 0) * 100) : 0;
      const net = Math.floor((qty * Number(row.dataset.price) * (10000 - discount) + 5000) / 10000);
      total += net + Math.floor((net * Number(row.dataset.rate) + 5000) / 10000);
    });
    shown.textContent = (total / 100).toLocaleString("en-US", { minimumFractionDigits: 2, maximumFractionDigits: 2 });
  };
  form.addEventListener("input", add);
  add();
})();