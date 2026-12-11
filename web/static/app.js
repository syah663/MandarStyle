document.querySelectorAll("[data-confirm]").forEach((button) => {
  button.addEventListener("click", (event) => {
    if (!window.confirm(button.dataset.confirm)) event.preventDefault();
  });
});

document.querySelectorAll("[data-back]").forEach((button) => {
  button.addEventListener("click", () => {
    if (history.length > 1) history.back();
    else window.location.assign("/");
  });
});

const pickup = document.querySelector('input[type="date"][name="ambil"]');
const returned = document.querySelector('input[type="date"][name="kembali"]');
if (pickup && returned) {
  const updatePeriod = () => {
    if (!pickup.value) return;
    returned.min = pickup.value;
    if (returned.value < pickup.value) returned.value = pickup.value;
    const limit = new Date(pickup.value + "T00:00:00Z");
    limit.setUTCDate(limit.getUTCDate() + 29);
    returned.max = limit.toISOString().slice(0, 10);
    if (returned.value > returned.max) returned.value = returned.max;
  };
  pickup.addEventListener("change", updatePeriod);
  updatePeriod();
}


// Responsive navigation: close on selection, Escape, or outside click.
const menuToggle = document.querySelector("[data-menu-toggle]");
const menu = document.querySelector("[data-menu]");
if (menuToggle && menu) {
  const closeMenu = () => {
    menu.classList.remove("is-open");
    menuToggle.setAttribute("aria-expanded", "false");
    menuToggle.setAttribute("aria-label", "Buka menu");
  };
  menuToggle.addEventListener("click", () => {
    const open = menuToggle.getAttribute("aria-expanded") !== "true";
    menuToggle.setAttribute("aria-expanded", String(open));
    menuToggle.setAttribute("aria-label", open ? "Tutup menu" : "Buka menu");
    menu.classList.toggle("is-open", open);
  });
  menu.querySelectorAll("a").forEach((link) => link.addEventListener("click", closeMenu));
  document.addEventListener("keydown", (event) => {
    if (event.key === "Escape") closeMenu();
  });
  document.addEventListener("click", (event) => {
    if (!menu.contains(event.target) && !menuToggle.contains(event.target)) closeMenu();
  });
}

// Keep broken or unavailable product photos from leaving an empty image frame.
document.querySelectorAll("img").forEach((image) => {
  image.addEventListener("error", () => {
    image.hidden = true;
    const fallback = document.createElement("div");
    fallback.className = "fallback";
    fallback.innerHTML = '<span aria-hidden="true">◆</span><span>Foto belum tersedia</span>';
    image.parentElement?.append(fallback);
  }, { once: true });
});
