// public site: the demo request dialog
(function () {
  var d = document.getElementById("contacto");
  if (!d || !d.showModal) return;
  function abrir() {
    if (d.open) d.close();
    d.showModal();
    var f = d.querySelector("input[name=nombre]");
    if (f && !f.value) f.focus();
  }
  document.querySelectorAll("[data-contacto]").forEach(function (a) {
    a.addEventListener("click", function (e) { e.preventDefault(); abrir(); });
  });
  d.querySelectorAll("[data-cerrar]").forEach(function (b) {
    b.addEventListener("click", function () { d.close(); });
  });
  // a click on the backdrop closes it
  d.addEventListener("click", function (e) { if (e.target === d) d.close(); });
  // shown again after a rejected submit, or from a #contacto link
  if (d.hasAttribute("open") || location.hash === "#contacto") abrir();
})();
