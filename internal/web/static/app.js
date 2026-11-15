// contabb: small progressive enhancements. Every page works without this
// script except the live helpers of the voucher form.
(function () {
  "use strict";

  // Menu groups: the one of the current page opens by itself; the others
  // remember whether the user left them open.
  var grupos = document.querySelectorAll(".side .grupo");
  var abiertos = {};
  try { abiertos = JSON.parse(localStorage.getItem("contabb.menu") || "{}") || {}; } catch (e) {}
  grupos.forEach(function (g) {
    if (abiertos[g.dataset.grupo] && !g.open) { g.open = true; }
    g.addEventListener("toggle", function () {
      if (g.open) { abiertos[g.dataset.grupo] = true; } else { delete abiertos[g.dataset.grupo]; }
      try { localStorage.setItem("contabb.menu", JSON.stringify(abiertos)); } catch (e) {}
    });
  });

  // Auto-submitting selectors (company/period bar, filters).
  document.querySelectorAll("[data-autosubmit]").forEach(function (el) {
    el.addEventListener("change", function () {
      var back = el.form.querySelector("input[name=volver]");
      if (back) back.value = location.pathname + location.search;
      el.form.submit();
    });
  });

  document.querySelectorAll("[data-print]").forEach(function (b) {
    b.addEventListener("click", function () { window.print(); });
  });

  // Point of sale: each row's price and amount, the total and the change.
  // The server computes the voucher; this is only a guide for the cashier.
  // a document typed fills the customer: registered, or SUNAT's or RENIEC's
  document.querySelectorAll("input[data-buscar-cliente]").forEach(function (input) {
    var info = input.parentNode.querySelector("[data-buscar-info]"), buscado = "";
    var poner = function (campo, valor) {
      var el = campo && input.form.querySelector("[name=" + campo + "]");
      if (el && valor && (el.value === "" || el.dataset.auto === "1")) { el.value = valor; el.dataset.auto = "1"; }
    };
    var buscar = function () {
      var n = input.value.trim();
      if (n === buscado || !/^(\d{8}|\d{11})$/.test(n)) return;
      buscado = n;
      if (info) { info.className = "muted"; info.textContent = "buscando…"; }
      fetch(input.dataset.buscarCliente + "?doc=" + encodeURIComponent(n))
        .then(function (r) { return r.json(); })
        .then(function (j) {
          if (j.error) { if (info) { info.className = "warn"; info.textContent = j.error; } return; }
          poner(input.dataset.buscarNombre, j.nombre);
          poner(input.dataset.buscarCorreo, j.email);
          poner(input.dataset.buscarDireccion, j.direccion);
          if (info) { info.className = "muted"; info.textContent = j.origen === "registrado" ? "cliente registrado" : "datos de " + j.origen; }
        })
        .catch(function () { if (info) { info.className = "warn"; info.textContent = "no se pudo consultar"; } });
    };
    input.addEventListener("input", buscar);
    input.addEventListener("change", buscar);
  });

  // a guest's document fills the record of a guest seen before, or RENIEC's
  // name for a new DNI; what was typed by hand is kept
  document.querySelectorAll("[data-hot-huesped]").forEach(function (fs) {
    var num = fs.querySelector("[name=h_numero]"), tipo = fs.querySelector("[name=h_tipo]");
    var info = fs.querySelector("[data-hot-huesped-info]"), buscado = "";
    var campos = { nombres: "h_nombres", apellidos: "h_apellidos", nacionalidad: "h_nacionalidad", pais: "h_pais", nacimiento: "h_nacimiento",
      sexo: "h_sexo", telefono: "h_telefono", correo: "h_correo", procedencia: "h_procedencia", profesion: "h_profesion", motivo: "h_motivo",
      tarjeta: "h_tarjeta", ingreso: "h_ingreso" };
    var buscar = function () {
      var n = num.value.trim(), k = tipo.value + ":" + n;
      if (n.length < 5 || k === buscado || (tipo.value === "1" && n.length !== 8)) return;
      buscado = k;
      fetch("/api/hotel/huesped?tipo=" + encodeURIComponent(tipo.value) + "&doc=" + encodeURIComponent(n))
        .then(function (r) { return r.json(); })
        .then(function (j) {
          if (j.error) { info.textContent = j.error; return; }
          Object.keys(campos).forEach(function (c) {
            var el = fs.querySelector("[name=" + campos[c] + "]");
            if (el && j[c] && el.value === "") el.value = j[c];
          });
          info.textContent = j.origen === "registrado" ? "huésped registrado" : "datos de " + j.origen;
        })
        .catch(function () { info.textContent = ""; });
    };
    num.addEventListener("change", buscar);
    num.addEventListener("input", function () { if (tipo.value === "1" && num.value.trim().length === 8) buscar(); });
  });

  // a booking suggests each room's price from the rates, and offers the
  // rooms of its type
  document.querySelectorAll("form[data-hot-reserva]").forEach(function (f) {
    var sugerir = function (tr) {
      var tipo = tr.querySelector("[name=tipo]").value, precio = tr.querySelector("[data-hot-precio]");
      var hab = tr.querySelector("[name=habitacion]");
      hab.querySelectorAll("option[data-tipo]").forEach(function (o) { o.hidden = tipo !== "" && o.dataset.tipo !== tipo; });
      var ll = f.querySelector("[name=llegada]").value, sa = f.querySelector("[name=salida]").value;
      if (!tipo || !ll || !sa) { precio.placeholder = "según tarifa"; return; }
      var ad = tr.querySelector("[name=adultos]"), ed = tr.querySelector("[name=edades]"), pl = tr.querySelector("[name=plan]");
      var pq = tr.querySelector("[name=paquete]"), cod = f.querySelector("[name=codigo_promocional]"), id = f.querySelector("[name=id]");
      fetch("/api/hotel/cotizar?tipo=" + tipo + "&llegada=" + ll + "&salida=" + sa + "&adultos=" + encodeURIComponent(ad.value || "1") +
        "&edades=" + encodeURIComponent(ed ? ed.value : "") + "&plan=" + encodeURIComponent(pl ? pl.value : "") +
        "&paquete=" + encodeURIComponent(pq ? pq.value : "") + "&codigo=" + encodeURIComponent(cod ? cod.value : "") +
        "&reserva=" + encodeURIComponent(id ? id.value : ""))
        .then(function (r) { return r.json(); })
        .then(function (j) {
          precio.placeholder = j.error ? "según tarifa" : (j.simbolo ? j.simbolo + " " : "") + j.promedio + " (" + j.noches + " noches: " + j.total + ")";
          var t = [j.error || "", j.aviso ? "Restricción: " + j.aviso : "", j.adicional && j.adicional !== "0.00" ? "incluye " + j.adicional +
            " por noche de adicionales" : "", j.paquete || "", j.promociones ? "Promoción: " + j.promociones : "", j.politica || ""];
          precio.title = t.filter(function (x) { return x; }).join(". ");
          precio.classList.toggle("warn", !!j.aviso);
          if (pl) pl.title = j.politica || "";
        });
    };
    f.querySelectorAll("[data-hot-linea]").forEach(function (tr) {
      tr.querySelector("[name=tipo]").addEventListener("change", function () { sugerir(tr); });
      ["adultos", "edades", "plan", "paquete"].forEach(function (n) {
        var i = tr.querySelector("[name=" + n + "]");
        if (i) i.addEventListener("change", function () { sugerir(tr); });
      });
      // a room chosen first sets its type
      tr.querySelector("[name=habitacion]").addEventListener("change", function (e) {
        var o = e.target.selectedOptions[0];
        if (o && o.dataset.tipo) { tr.querySelector("[name=tipo]").value = o.dataset.tipo; sugerir(tr); }
      });
      var o = tr.querySelector("[name=habitacion]").selectedOptions[0];
      if (o && o.dataset.tipo && !tr.querySelector("[name=tipo]").value) tr.querySelector("[name=tipo]").value = o.dataset.tipo;
      if (tr.querySelector("[name=tipo]").value) sugerir(tr);
    });
    ["llegada", "salida", "codigo_promocional", "moneda"].forEach(function (k) {
      f.querySelector("[name=" + k + "]").addEventListener("change", function () {
        f.querySelectorAll("[data-hot-linea]").forEach(sugerir);
      });
    });
  });

  // the kitchen screen reloads itself; a round's tickets print themselves
  // (silently in a kiosk-mode browser)
  document.querySelectorAll("[data-recargar]").forEach(function (el) {
    setTimeout(function () { location.reload(); }, (parseInt(el.dataset.recargar, 10) || 30) * 1000);
  });
  if (document.querySelector("[data-autoimprimir]")) setTimeout(function () { window.print(); }, 300);
  document.querySelectorAll("form[data-pos]").forEach(function (f) {
    var precios = {}, monedas = {};
    document.querySelectorAll("#po-productos option").forEach(function (o) {
      precios[o.value.toUpperCase()] = parseFloat(o.dataset.precio);
      monedas[o.value.toUpperCase()] = o.dataset.moneda || "PEN";
    });
    var num = function (v) { var n = parseFloat(String(v || "").replace(/,/g, "")); return isNaN(n) ? 0 : n; };
    var fmt = function (n) { return n.toLocaleString("es-PE", { minimumFractionDigits: 2, maximumFractionDigits: 2 }); };
    var r2 = function (n) { return Math.round(n * 100) / 100; };
    var calcular = function () {
      // dollars are worth the commercial buying rate; in a voucher in dollars the soles, the selling rate
      var tcEl = f.querySelector("[data-pos-tc]"), tc = tcEl ? num(tcEl.dataset.posTc) : 0, tv = tcEl ? num(tcEl.dataset.posTcVenta) : 0;
      var monEl = f.querySelector("[name=moneda]:checked"), enUSD = !!monEl && monEl.value === "USD" && tc > 0 && tv > 0;
      var total = 0;
      f.querySelectorAll("[data-pos-fila]").forEach(function (tr) {
        var cod = tr.querySelector("[name=producto]").value.trim().toUpperCase();
        var p = precios[cod];
        // a price in soles goes to dollars at the buying rate; one in dollars is sold only in dollars
        if (p >= 0 && enUSD && monedas[cod] !== "USD") { p = p / tc; }
        if (p >= 0 && !enUSD && monedas[cod] === "USD") { p = -1; }
        var cant = tr.querySelector("[name=cantidad]").value.trim() === "" ? 1 : num(tr.querySelector("[name=cantidad]").value);
        var imp = cod && p >= 0 ? r2(p * cant) : 0;
        tr.querySelector("[data-pos-precio]").textContent = cod && p >= 0 ? fmt(p) : "";
        tr.querySelector("[data-pos-importe]").textContent = imp ? fmt(imp) : "";
        total += imp;
      });
      total = r2(total);
      var simbolo = f.querySelector("[data-pos-simbolo]");
      if (simbolo) simbolo.textContent = enUSD ? "US$" : "S/";
      var otros = 0, efectivo = 0, dolares = 0;
      f.querySelectorAll("[data-pos-medio]").forEach(function (i) {
        var v = num(i.value), usd = i.hasAttribute("data-pos-usd");
        if (i.dataset.posMedio === "efectivo") { efectivo = v; }
        else if (i.dataset.posMedio === "efectivo_usd") { dolares = v; }
        else if (enUSD) { otros += usd ? v : r2(v / tv); }
        else { otros += usd ? r2(v * tc) : v; }
      });
      f.querySelector("[data-pos-total]").textContent = total ? fmt(total) : "—";
      var debe = r2(total - otros), elegido = f.querySelector("[name=vuelto_moneda]:checked"), en = elegido ? elegido.value : "";
      var texto = "—";
      if (enUSD) {
        texto = "US$ 0.00";
        if (debe > 0 && (efectivo > 0 || dolares > 0)) {
          // the dollars handed leave so much to pay, in soles at the selling rate
          var faltaUSD = Math.max(r2(debe - dolares), 0), faltaPEN = r2(faltaUSD * tv);
          var vm = en || (efectivo === 0 && dolares > 0 ? "USD" : "PEN");
          if (efectivo < faltaPEN) {
            texto = efectivo === 0 ? "faltan US$ " + fmt(faltaUSD) : "faltan S/ " + fmt(r2(faltaPEN - efectivo));
          } else if (vm === "USD") {
            if (dolares === 0 || efectivo > r2(debe * tv)) {
              texto = "el vuelto en dólares sale de los dólares: elija soles";
            } else {
              var v = r2(dolares - (debe - Math.min(r2(efectivo / tv), debe)));
              texto = "US$ " + fmt(v) + " (S/ " + fmt(r2(v * tc)) + ")";
            }
          } else {
            // the dollars pay first; the dollars left over go back in soles at the buying rate
            texto = "S/ " + fmt(dolares >= debe ? r2(r2((dolares - debe) * tc) + efectivo) : r2(efectivo - faltaPEN));
          }
        }
      } else {
        var valorUSD = r2(dolares * tc);
        var vuelto = (efectivo > 0 || dolares > 0) && debe > 0 ? r2(efectivo + valorUSD - debe) : 0;
        texto = vuelto < 0 ? "faltan S/ " + fmt(-vuelto) : "S/ " + fmt(vuelto);
        // change in dollars: suggested when only dollars were handed, always with its value in soles
        if (vuelto > 0 && dolares > 0 && tc > 0 && (en === "USD" || en === "" && efectivo === 0) && efectivo <= debe) {
          texto = "US$ " + fmt(r2(vuelto / tc)) + " (S/ " + fmt(vuelto) + ")";
        }
      }
      f.querySelector("[data-pos-vuelto]").textContent = texto;
    };
    f.querySelectorAll("[name=moneda]").forEach(function (r) { r.addEventListener("change", calcular); });
    f.querySelectorAll("[name=vuelto_moneda]").forEach(function (r) { r.addEventListener("change", calcular); });
    f.addEventListener("input", calcular);
    // a barcode reader ends with Enter: go to the next row, do not submit
    f.addEventListener("keydown", function (e) {
      if (e.key !== "Enter" || e.target.tagName !== "INPUT" || !e.target.closest("[data-pos-fila]")) return;
      e.preventDefault();
      var tr = e.target.closest("[data-pos-fila]").nextElementSibling;
      var sig = tr && tr.querySelector("[name=producto]");
      if (sig) { sig.focus(); } else { var m = f.querySelector("[data-pos-medio]"); if (m) m.focus(); }
    });
    // product grid: a tap adds one unit, in the row of the product or the first empty one
    f.querySelectorAll("[data-pos-pestana]").forEach(function (b) {
      b.addEventListener("click", function () {
        f.querySelectorAll("[data-pos-pestana]").forEach(function (x) { x.setAttribute("aria-selected", x === b ? "true" : "false"); });
        f.querySelectorAll("[data-pos-panel]").forEach(function (p) { p.hidden = p.dataset.posPanel !== b.dataset.posPestana; });
      });
    });
    f.querySelectorAll("[data-pos-agregar]").forEach(function (b) {
      b.addEventListener("click", function () {
        var cod = b.dataset.posAgregar, libre = null, hecho = false;
        f.querySelectorAll("[data-pos-fila]").forEach(function (tr) {
          var p = tr.querySelector("[name=producto]"), c = tr.querySelector("[name=cantidad]");
          if (hecho) return;
          if (p.value.trim().toUpperCase() === cod) {
            c.value = String((c.value.trim() === "" ? 1 : num(c.value)) + 1);
            hecho = true;
          } else if (!libre && p.value.trim() === "") {
            libre = tr;
          }
        });
        if (!hecho && libre) libre.querySelector("[name=producto]").value = cod;
        calcular();
      });
    });
    // a DNI or RUC typed fills the customer: registered, or else from SUNAT
    // or RENIEC; what the cashier typed by hand is kept
    var doc = f.querySelector("[data-pos-cliente]"), docInfo = f.querySelector("[data-pos-cliente-info]"), buscado = "";
    var llenar = function (campo, valor) {
      var el = f.querySelector("[name=" + campo + "]");
      if (el && valor && (el.value === "" || el.dataset.auto === "1")) { el.value = valor; el.dataset.auto = "1"; }
    };
    var buscarCliente = function () {
      var n = doc.value.trim();
      if (n === buscado || !/^(\d{8}|\d{11})$/.test(n)) return;
      buscado = n;
      docInfo.className = "muted";
      docInfo.textContent = "buscando…";
      fetch("/api/pos/cliente?doc=" + encodeURIComponent(n))
        .then(function (r) { return r.json(); })
        .then(function (j) {
          if (doc.value.trim() !== n) return;
          if (j.error) { docInfo.className = "warn"; docInfo.textContent = j.error; return; }
          llenar("cliente_nombre", j.nombre);
          llenar("cliente_direccion", j.direccion);
          llenar("cliente_email", j.email);
          docInfo.className = "muted";
          docInfo.textContent = j.origen === "registrado" ? "cliente registrado" : "datos de " + j.origen;
        })
        .catch(function () { docInfo.className = "warn"; docInfo.textContent = "no se pudo consultar"; });
    };
    ["cliente_nombre", "cliente_direccion", "cliente_email"].forEach(function (c) {
      var el = f.querySelector("[name=" + c + "]");
      if (el) el.addEventListener("input", function () { el.dataset.auto = ""; });
    });
    if (doc) {
      doc.addEventListener("input", function () {
        if (/^(\d{8}|\d{11})$/.test(doc.value.trim())) buscarCliente();
        else { docInfo.textContent = ""; buscado = ""; }
      });
      doc.addEventListener("change", buscarCliente);
    }
    // F2 charges, F4 puts the sale on hold, Esc clears the field
    document.addEventListener("keydown", function (e) {
      var b = e.key === "F2" ? f.querySelector("[data-pos-cobrar]") : e.key === "F4" ? f.querySelector("[data-pos-espera]") : null;
      if (b) { e.preventDefault(); b.click(); return; }
      if (e.key === "Escape" && e.target.tagName === "INPUT" && f.contains(e.target)) { e.target.value = ""; calcular(); }
    });
    calcular();
    var primero = f.querySelector("[name=producto]");
    if (primero) primero.focus();
  });

  document.querySelectorAll("form[data-confirm]").forEach(function (f) {
    f.addEventListener("submit", function (e) {
      if (!confirm(f.dataset.confirm)) e.preventDefault();
    });
  });

  // the workers' portal: the mark carries the phone's location when it can
  document.querySelectorAll("form[data-geo]").forEach(function (f) {
    var estado = f.querySelector(".geo-estado"), enviando = false;
    f.addEventListener("submit", function (e) {
      if (enviando || !navigator.geolocation) return;
      e.preventDefault();
      if (estado) estado.textContent = "Obteniendo la ubicación…";
      var enviar = function () { enviando = true; f.submit(); };
      navigator.geolocation.getCurrentPosition(function (p) {
        f.latitud.value = p.coords.latitude;
        f.longitud.value = p.coords.longitude;
        f.precision.value = p.coords.accuracy;
        enviar();
      }, function () {
        if (f.dataset.geo === "exigir") {
          if (estado) estado.textContent = "Permita el acceso a la ubicación del celular para marcar.";
          return;
        }
        enviar();
      }, { enableHighAccuracy: true, timeout: 15000, maximumAge: 0 });
    });
  });

  // copies the value of the input named in data-copiar
  document.querySelectorAll("[data-copiar]").forEach(function (b) {
    b.addEventListener("click", function () {
      var input = document.getElementById(b.dataset.copiar);
      input.select();
      var hecho = function () { b.textContent = "Copiado"; };
      if (navigator.clipboard) navigator.clipboard.writeText(input.value).then(hecho);
      else if (document.execCommand("copy")) hecho();
    });
  });

  // RUC/DNI lookup: fills the name field named in data-consulta.
  document.querySelectorAll("input[data-consulta]").forEach(function (input) {
    var target = input.form.querySelector("[name=" + input.dataset.consulta + "]");
    var btn = document.createElement("button");
    btn.type = "button";
    btn.textContent = "Buscar";
    btn.title = "Buscar el RUC en SUNAT o el DNI en RENIEC";
    var info = document.createElement("small");
    input.insertAdjacentElement("afterend", btn);
    btn.insertAdjacentElement("afterend", info);
    btn.addEventListener("click", function () {
      var num = input.value.trim();
      info.className = "muted";
      info.textContent = "buscando…";
      btn.disabled = true;
      fetch("/api/documento?numero=" + encodeURIComponent(num))
        .then(function (r) { return r.json(); })
        .then(function (j) {
          if (j.error) { info.className = "warn"; info.textContent = j.error; return; }
          // a form with the surnames apart fills each part (DNI)
          var pat = input.dataset.consultaPaterno && input.form.querySelector("[name=" + input.dataset.consultaPaterno + "]");
          var mat = input.dataset.consultaMaterno && input.form.querySelector("[name=" + input.dataset.consultaMaterno + "]");
          if (pat && j.nombres) {
            pat.value = j.ap_paterno || "";
            if (mat) mat.value = j.ap_materno || "";
            if (target) target.value = j.nombres;
          } else if (target) target.value = j.nombre;
          var dir = input.dataset.consultaDireccion && input.form.querySelector("[name=" + input.dataset.consultaDireccion + "]");
          if (dir && j.direccion) dir.value = j.direccion;
          var ubi = input.dataset.consultaUbigeo && input.form.querySelector("[name=" + input.dataset.consultaUbigeo + "]");
          if (ubi && j.ubigeo) { ubi.value = j.ubigeo; ubi.dispatchEvent(new Event("change")); }
          var avisos = [];
          if (j.estado && j.estado !== "ACTIVO") avisos.push(j.estado);
          if (j.condicion && j.condicion !== "HABIDO") avisos.push(j.condicion);
          info.className = avisos.length ? "warn" : "muted";
          info.textContent = avisos.length ? "Atención: " + avisos.join(", ") : (j.direccion || "encontrado");
        })
        .catch(function () { info.className = "warn"; info.textContent = "no se pudo consultar"; })
        .finally(function () { btn.disabled = false; });
    });
  });

  // ubigeo: search districts by name, show the full name of the code
  document.querySelectorAll("input[data-ubigeo]").forEach(function (input) {
    var dl = document.getElementById(input.getAttribute("list"));
    var nombre = input.parentNode.querySelector("[data-ubigeo-nombre]");
    var vistos = {}, espera;
    function mostrar() {
      var c = input.value.trim();
      if (!c) { nombre.textContent = ""; return; }
      if (vistos[c]) { nombre.textContent = vistos[c]; nombre.className = "muted"; return; }
      buscar(c).then(function () {
        nombre.textContent = vistos[c] || (/^\d{6}$/.test(c) ? "ubigeo inexistente" : "elija un distrito de la lista");
        nombre.className = vistos[c] ? "muted" : "warn";
      });
    }
    function buscar(q) {
      return fetch("/api/ubigeos?q=" + encodeURIComponent(q)).then(function (r) { return r.json(); }).then(function (l) {
        dl.innerHTML = "";
        (l || []).forEach(function (u) {
          vistos[u.codigo] = u.nombre;
          var o = document.createElement("option");
          o.value = u.codigo;
          o.label = u.nombre;
          o.textContent = u.nombre;
          dl.appendChild(o);
        });
      });
    }
    input.addEventListener("input", function () {
      var q = input.value.trim();
      clearTimeout(espera);
      if (q.length < 2) return;
      espera = setTimeout(function () { buscar(q); }, 200);
    });
    input.addEventListener("change", mostrar);
    mostrar();
  });

  // occupation of SUNAT's table 30: search by name, show the name of the code
  document.querySelectorAll("input[data-ocupacion]").forEach(function (input) {
    var dl = document.getElementById(input.getAttribute("list"));
    var nombre = input.parentNode.querySelector("[data-ocupacion-nombre]");
    var vistos = {}, espera;
    function buscar(q) {
      return fetch("/api/ocupaciones?q=" + encodeURIComponent(q)).then(function (r) { return r.json(); }).then(function (l) {
        dl.innerHTML = "";
        (l || []).forEach(function (o) {
          vistos[o.codigo] = o.nombre;
          var op = document.createElement("option");
          op.value = o.codigo;
          op.label = o.nombre;
          op.textContent = o.nombre;
          dl.appendChild(op);
        });
      });
    }
    input.addEventListener("input", function () {
      var q = input.value.trim();
      clearTimeout(espera);
      if (q.length < 3) return;
      espera = setTimeout(function () { buscar(q); }, 200);
    });
    input.addEventListener("change", function () {
      var c = input.value.trim();
      if (vistos[c]) { nombre.textContent = vistos[c]; nombre.className = "muted"; return; }
      buscar(c).then(function () {
        nombre.textContent = vistos[c] || "elija una ocupación de la lista";
        nombre.className = vistos[c] ? "muted" : "warn";
      });
    });
  });

  document.querySelectorAll("[data-confirm-click]").forEach(function (b) {
    b.addEventListener("click", function (e) {
      if (!confirm(b.dataset.confirmClick)) e.preventDefault();
    });
  });

  // a day's box marks or clears that day's vouchers to send
  document.querySelectorAll("[data-marcar-dia]").forEach(function (c) {
    c.addEventListener("change", function () {
      document.querySelectorAll("[data-dia='" + c.dataset.marcarDia + "']").forEach(function (x) { x.checked = c.checked; });
    });
  });

  // electronic voucher form: item rows, catalogue and live totals
  // item rows of a voucher or sales template: catalogue, add, remove, load
  function filasItems(form, calcular) {
    var tbody = form.querySelector("#items tbody");
    var plantilla = tbody.rows[tbody.rows.length - 1].cloneNode(true);
    plantilla.querySelectorAll("input").forEach(function (i) { i.value = i.name === "item_cantidad" ? "1" : ""; });
    plantilla.querySelector("[name=item_anticipo]").value = "no";
    plantilla.querySelector("[name=item_series]").hidden = true;
    plantilla.querySelector(".item-total").textContent = "";
    var productos = {};
    var dl = document.getElementById("dl-productos");
    // the catalogue, priced with the order's price list when it has one
    var lista = form.querySelector("[name=lista_precios]");
    function catalogo() {
      var q = lista && lista.value ? "?lista=" + encodeURIComponent(lista.value) : "";
      fetch("/api/productos" + q).then(function (r) { return r.json(); }).then(function (list) {
        productos = {};
        dl.innerHTML = "";
        (list || []).forEach(function (p) {
          productos[p.Codigo] = p;
          var o = document.createElement("option");
          o.value = p.Codigo;
          o.textContent = p.Descripcion;
          dl.appendChild(o);
        });
      });
    }
    catalogo();
    if (lista) lista.addEventListener("change", catalogo);
    form.addEventListener("change", function (e) {
      if (e.target.name !== "item_producto") return;
      var p = productos[e.target.value.trim().toUpperCase()], tr = e.target.closest("tr");
      if (p) {
        tr.querySelector("[name=item_descripcion]").value = p.Descripcion;
        tr.querySelector("[name=item_unidad]").value = p.Unidad;
        tr.querySelector("[name=item_valor]").value = p.ValorUnitario;
        tr.querySelector("[name=item_tipo_igv]").value = String(p.TipoIGV);
        tr.querySelector("[name=item_cuenta]").value = p.CuentaVentas;
        tr.querySelector("[name=item_codigo_sunat]").value = p.CodigoSunat;
      }
      tr.querySelector("[name=item_series]").hidden = !(p && p.Series);
      tr.querySelector("[name=item_series]").hidden = !(p && p.Series);
    });
    tbody.addEventListener("click", function (e) {
      if (!e.target.classList.contains("quitar")) return;
      if (tbody.rows.length > 1) e.target.closest("tr").remove();
      calcular();
    });
    document.getElementById("agregar-item").addEventListener("click", function () {
      var tr = plantilla.cloneNode(true);
      tbody.appendChild(tr);
      tr.querySelector("[name=item_producto]").focus();
    });
    return {
      tbody: tbody,
      // cargar replaces the rows with the items of a template
      cargar: function (items) {
        tbody.innerHTML = "";
        (items.length ? items : [{}]).forEach(function (it) {
          var tr = plantilla.cloneNode(true), set = function (n, v) { if (v !== undefined && v !== null) tr.querySelector("[name=" + n + "]").value = String(v); };
          set("item_producto", it.producto); set("item_codigo_sunat", it.codigo_sunat); set("item_descripcion", it.descripcion);
          set("item_unidad", it.unidad); set("item_cantidad", it.cantidad); set("item_valor", it.valor_unitario); set("item_descuento", it.descuento);
          set("item_tipo_igv", it.tipo_ivap ? "ivap" + it.tipo_ivap : (it.tipo_igv || 1)); set("item_isc", it.isc); set("item_tipo_isc", it.tipo_isc || 0);
          set("item_bolsas", it.impuesto_bolsas); set("item_anticipo", it.anticipo_regularizacion ? "si" : "no");
          set("item_anticipo_serie", it.anticipo_serie); set("item_anticipo_numero", it.anticipo_numero || ""); set("item_cuenta", it.cuenta_ventas);
          tbody.appendChild(tr);
        });
        calcular();
      }
    };
  }

  // usarPlantilla wires the template picker of a form with item rows
  function usarPlantilla(form, filas) {
    var usar = document.getElementById("usar-plantilla");
    if (usar) usar.querySelector("button").addEventListener("click", function () {
      fetch("/api/plantillas/" + usar.querySelector("select").value).then(function (r) { return r.json(); }).then(function (j) {
        filas.cargar(j.items || []);
        var obs = form.querySelector("[name=observaciones]");
        if (obs && !obs.value && j.observaciones) obs.value = j.observaciones;
      });
    });
  }

  var plantillaForm = document.getElementById("plantilla");
  if (plantillaForm && plantillaForm.querySelector("#items")) filasItems(plantillaForm, function () {});
  var ordenForm = document.getElementById("orden");
  if (ordenForm) usarPlantilla(ordenForm, filasItems(ordenForm, function () {}));

  var cpe = document.getElementById("cpe");
  if (cpe) {
    var filas = filasItems(cpe, function () { calcular(); });
    var tbody = filas.tbody;
    usarPlantilla(cpe, filas);
    var tipo = cpe.querySelector("[name=tipo]"), serie = cpe.querySelector("[name=serie]");
    function porTipo() {
      cpe.querySelector("#nota").hidden = tipo.value !== "07" && tipo.value !== "08";
      var visible = null;
      Array.prototype.forEach.call(serie.options, function (o) {
        o.hidden = !!o.dataset.tipo && o.dataset.tipo !== tipo.value;
        if (!o.hidden && !visible) visible = o;
      });
      if (serie.selectedOptions[0] && serie.selectedOptions[0].hidden && visible) serie.value = visible.value;
    }
    tipo.addEventListener("change", porTipo);
    porTipo();
    var totales = document.getElementById("totales");
    var espera;
    function calcular() { clearTimeout(espera); espera = setTimeout(recalcular, 400); }
    function recalcular() {
      var body = new URLSearchParams(new FormData(cpe));
      fetch("/api/cpe/calcular", { method: "POST", body: body }).then(function (r) { return r.json(); }).then(function (j) {
        if (j.error) { totales.className = "wide warn"; totales.textContent = j.error; return; }
        var t = j.totales, partes = [];
        [["Gravada", t.gravada], ["Exonerada", t.exonerada], ["Inafecta", t.inafecta], ["Gratuita", t.gratuita], ["Descuentos", t.descuento],
         ["Anticipos", t.anticipo], ["IGV", t.igv], ["ISC", t.isc], ["ICBPER", t.bolsas], ["Otros cargos", t.otros_cargos]].forEach(function (p) {
          if (p[1] && p[1] !== "0.00") partes.push(p[0] + " " + p[1]);
        });
        partes.push("TOTAL " + t.total);
        if (t.percepcion) partes.push("percepción " + t.percepcion + " → " + t.total_con_percepcion);
        if (t.retencion) partes.push("retención " + t.retencion);
        if (j.detraccion_total) partes.push("detracción S/ " + j.detraccion_total);
        totales.className = "wide totales";
        totales.textContent = partes.join(" · ");
        var filas = Array.prototype.filter.call(tbody.rows, function (tr) {
          var f = function (n) { return tr.querySelector("[name=" + n + "]").value.trim(); };
          return f("item_descripcion") || f("item_valor") || f("item_producto");
        });
        (j.items || []).forEach(function (it, i) { if (filas[i]) filas[i].querySelector(".item-total").textContent = it.total; });
      });
    }
    cpe.addEventListener("input", calcular);
    cpe.addEventListener("change", calcular);
    calcular();
  }

  // guía de remisión form: transport by modality, rows of goods, catalogue
  var guia = document.getElementById("guia");
  if (guia) {
    var bienes = guia.querySelector("#guia-items tbody");
    var fila = bienes.rows[bienes.rows.length - 1].cloneNode(true);
    fila.querySelectorAll("input").forEach(function (i) { i.value = i.name === "item_unidad" ? "NIU" : ""; });
    fila.querySelector("[name=item_series]").hidden = true;
    var catalogo = {};
    var dlBienes = document.getElementById("dl-productos");
    fetch("/api/productos").then(function (r) { return r.json(); }).then(function (list) {
      (list || []).forEach(function (p) {
        catalogo[p.Codigo] = p;
        var o = document.createElement("option");
        o.value = p.Codigo;
        o.textContent = p.Descripcion;
        dlBienes.appendChild(o);
      });
    });
    var modalidad = guia.querySelector("[name=modalidad]"), m1l = guia.querySelector("[name=vehiculo_m1l]");
    function porModalidad() {
      guia.querySelectorAll("fieldset[data-modalidad]").forEach(function (fs) { fs.hidden = fs.dataset.modalidad !== modalidad.value; });
      guia.querySelectorAll("[name=placa], [name^=conductor_]").forEach(function (i) { i.disabled = m1l.checked; });
    }
    modalidad.addEventListener("change", porModalidad);
    m1l.addEventListener("change", porModalidad);
    porModalidad();
    guia.addEventListener("change", function (e) {
      if (e.target.name !== "item_codigo") return;
      var p = catalogo[e.target.value.trim().toUpperCase()], tr = e.target.closest("tr");
      if (p) {
        tr.querySelector("[name=item_descripcion]").value = p.Descripcion;
        tr.querySelector("[name=item_unidad]").value = p.Unidad;
        tr.querySelector("[name=item_codigo_sunat]").value = p.CodigoSunat;
      }
    });
    bienes.addEventListener("click", function (e) {
      if (e.target.classList.contains("quitar") && bienes.rows.length > 1) e.target.closest("tr").remove();
    });
    document.getElementById("agregar-bien").addEventListener("click", function () {
      var tr = fila.cloneNode(true);
      bienes.appendChild(tr);
      tr.querySelector("[name=item_codigo]").focus();
    });
  }

  // purchase order form: line rows, the catalogue (cost and account) and
  // an estimated total
  var compra = document.getElementById("compra");
  if (compra) {
    var lineasOC = compra.querySelector("#lineas-oc tbody");
    var filaOC = lineasOC.rows[lineasOC.rows.length - 1].cloneNode(true);
    filaOC.querySelectorAll("input").forEach(function (i) { i.value = ""; });
    filaOC.querySelector("[name=l_tipo_igv]").value = "1";
    filaOC.querySelector("[name=l_centro]").value = "";
    filaOC.querySelector(".linea-total").textContent = "";
    var catOC = {};
    fetch("/api/productos").then(function (r) { return r.json(); }).then(function (list) {
      var dlOC = document.getElementById("dl-productos");
      (list || []).forEach(function (p) {
        catOC[p.Codigo] = p;
        var o = document.createElement("option");
        o.value = p.Codigo;
        o.textContent = p.Descripcion;
        dlOC.appendChild(o);
      });
    });
    var numOC = function (v) { var n = parseFloat(String(v || "").replace(",", ".")); return isNaN(n) ? 0 : n; };
    var totalOC = function () {
      var total = 0;
      Array.prototype.forEach.call(lineasOC.rows, function (tr) {
        var t = numOC(tr.querySelector("[name=l_cantidad]").value) * numOC(tr.querySelector("[name=l_valor]").value);
        if (tr.querySelector("[name=l_tipo_igv]").value === "1") t *= 1.18;
        tr.querySelector(".linea-total").textContent = t ? t.toFixed(2) : "";
        total += Math.round(t * 100) / 100;
      });
      document.getElementById("oc-total").textContent = total ? total.toFixed(2) : "";
    };
    compra.addEventListener("input", totalOC);
    compra.addEventListener("change", function (e) {
      if (e.target.name === "l_producto") {
        var p = catOC[e.target.value.trim().toUpperCase()], tr = e.target.closest("tr");
        if (p) {
          tr.querySelector("[name=l_descripcion]").value = p.Descripcion;
          tr.querySelector("[name=l_unidad]").value = p.Unidad;
          if (p.ValorCompra && p.ValorCompra !== "0") tr.querySelector("[name=l_valor]").value = p.ValorCompra;
          tr.querySelector("[name=l_tipo_igv]").value = p.TipoIGV === 8 || p.TipoIGV === 9 ? String(p.TipoIGV) : "1";
          tr.querySelector("[name=l_cuenta]").placeholder = p.CuentaCompras || "";
          if (!tr.querySelector("[name=l_cantidad]").value) tr.querySelector("[name=l_cantidad]").value = "1";
        }
      }
      totalOC();
    });
    lineasOC.addEventListener("click", function (e) {
      if (!e.target.classList.contains("quitar")) return;
      if (lineasOC.rows.length > 1) e.target.closest("tr").remove();
      totalOC();
    });
    document.getElementById("agregar-linea").addEventListener("click", function () {
      var tr = filaOC.cloneNode(true);
      lineasOC.appendChild(tr);
      tr.querySelector("[name=l_producto]").focus();
    });
  }

  // requisition form: line rows filled from the catalogue
  var reqForm = document.getElementById("requerimiento");
  if (reqForm) {
    var lineasRQ = reqForm.querySelector("#lineas-rq tbody");
    var filaRQ = lineasRQ.rows[lineasRQ.rows.length - 1].cloneNode(true);
    filaRQ.querySelectorAll("input").forEach(function (i) { i.value = ""; });
    var catRQ = {};
    fetch("/api/productos").then(function (r) { return r.json(); }).then(function (list) {
      var dl = document.getElementById("dl-productos");
      (list || []).forEach(function (p) {
        catRQ[p.Codigo] = p;
        var o = document.createElement("option");
        o.value = p.Codigo;
        o.textContent = p.Descripcion;
        dl.appendChild(o);
      });
    });
    reqForm.addEventListener("change", function (e) {
      if (e.target.name !== "l_producto") return;
      var p = catRQ[e.target.value.trim().toUpperCase()], tr = e.target.closest("tr");
      if (!p) return;
      tr.querySelector("[name=l_descripcion]").value = p.Descripcion;
      tr.querySelector("[name=l_unidad]").value = p.Unidad;
      if (!tr.querySelector("[name=l_cantidad]").value) tr.querySelector("[name=l_cantidad]").value = "1";
    });
    lineasRQ.addEventListener("click", function (e) {
      if (e.target.classList.contains("quitar") && lineasRQ.rows.length > 1) e.target.closest("tr").remove();
    });
    document.getElementById("agregar-linea").addEventListener("click", function () {
      var tr = filaRQ.cloneNode(true);
      lineasRQ.appendChild(tr);
      tr.querySelector("[name=l_producto]").focus();
    });
  }

  // datalists marked data-catalogo offer the stocked goods of the catalogue
  var dlCatalogo = document.querySelector("datalist[data-catalogo]");
  if (dlCatalogo) {
    fetch("/api/productos").then(function (r) { return r.json(); }).then(function (list) {
      (list || []).forEach(function (p) {
        if (!p.Inventariable) return;
        var o = document.createElement("option");
        o.value = p.Codigo;
        o.textContent = p.Descripcion;
        dlCatalogo.appendChild(o);
      });
    });
  }

  // inventory movement form: add and remove lines
  var movForm = document.getElementById("movimiento");
  if (movForm) {
    var lineasMov = movForm.querySelector("#lineas-mov tbody");
    var filaMov = lineasMov.rows[lineasMov.rows.length - 1].cloneNode(true);
    filaMov.querySelectorAll("input").forEach(function (i) { i.value = ""; });
    lineasMov.addEventListener("click", function (e) {
      if (e.target.classList.contains("quitar") && lineasMov.rows.length > 1) e.target.closest("tr").remove();
    });
    document.getElementById("agregar-linea").addEventListener("click", function () {
      var tr = filaMov.cloneNode(true);
      lineasMov.appendChild(tr);
      tr.querySelector("[name=l_producto]").focus();
    });
  }

  // payment scheduling: editing a document's amounts selects it, and the
  // selected documents are totalled
  var pagoForm = document.getElementById("programar-pagos");
  if (pagoForm) {
    var cents = function (v) { var n = parseFloat(String(v || "").replace(/,/g, "")); return isNaN(n) ? 0 : Math.round(n * 100); };
    var totalPagos = function () {
      var t = 0, neto = 0, n = 0;
      pagoForm.querySelectorAll("tr[data-doc]").forEach(function (tr) {
        var neto1 = cents(tr.querySelector(".importe").value) - cents(tr.querySelector(".detraccion").value) - cents(tr.querySelector(".retencion").value);
        tr.querySelector(".neto").textContent = (neto1 / 100).toFixed(2);
        if (!tr.querySelector("[name=doc]").checked) return;
        n++;
        t += cents(tr.querySelector(".importe").value);
        neto += neto1;
      });
      document.getElementById("pagos-total").textContent = n ? n + (n === 1 ? " documento · " : " documentos · ") + (t / 100).toFixed(2) + " · " + (pagoForm.getAttribute("data-neto") || "al proveedor") + " " + (neto / 100).toFixed(2) : "";
    };
    pagoForm.addEventListener("input", function (e) {
      var tr = e.target.closest("tr[data-doc]");
      if (tr && e.target.name !== "doc") tr.querySelector("[name=doc]").checked = true;
      totalPagos();
    });
    pagoForm.addEventListener("change", totalPagos);
    totalPagos();
  }

  // opportunities board: drag a card to another stage
  var kanban = document.querySelector("[data-kanban]");
  if (kanban) {
    var arrastrada = null;
    kanban.addEventListener("dragstart", function (e) {
      arrastrada = e.target.closest(".kanban-card");
      if (!arrastrada) return;
      e.dataTransfer.effectAllowed = "move";
      e.dataTransfer.setData("text/plain", arrastrada.getAttribute("data-id"));
      arrastrada.classList.add("arrastrando");
    });
    kanban.addEventListener("dragend", function () {
      if (arrastrada) arrastrada.classList.remove("arrastrando");
      kanban.querySelectorAll(".kanban-col.sobre").forEach(function (c) { c.classList.remove("sobre"); });
    });
    kanban.addEventListener("dragover", function (e) {
      var col = e.target.closest(".kanban-col");
      if (!col || !arrastrada) return;
      e.preventDefault();
      kanban.querySelectorAll(".kanban-col.sobre").forEach(function (c) { if (c !== col) c.classList.remove("sobre"); });
      col.classList.add("sobre");
    });
    kanban.addEventListener("drop", function (e) {
      var col = e.target.closest(".kanban-col");
      if (!col || !arrastrada) return;
      e.preventDefault();
      col.classList.remove("sobre");
      var card = arrastrada, origen = card.closest(".kanban-col"), etapa = col.getAttribute("data-etapa");
      if (origen === col) return;
      var motivo = "";
      if (etapa === "perdida") {
        motivo = window.prompt("¿Por qué se perdió?") || "";
        if (!motivo.trim()) return;
      }
      var body = new URLSearchParams();
      body.set("csrf", kanban.getAttribute("data-csrf"));
      body.set("etapa", etapa);
      body.set("motivo", motivo);
      col.querySelector(".kanban-cards").appendChild(card);
      fetch("/crm/oportunidades/" + card.getAttribute("data-id") + "/etapa", {
        method: "POST", body: body, credentials: "same-origin", headers: { "X-Requested-With": "fetch" }
      }).then(function (r) {
        if (r.ok) { window.location.reload(); return; }
        origen.querySelector(".kanban-cards").appendChild(card);
        r.text().then(function (t) { window.alert(t || "No se pudo mover la oportunidad."); });
      }).catch(function () {
        origen.querySelector(".kanban-cards").appendChild(card);
        window.alert("No se pudo mover la oportunidad.");
      });
    });
  }

  var form = document.getElementById("voucher");
  if (!form) return;

  var body = document.getElementById("lines");
  var dlCuentas = document.getElementById("dl-cuentas");
  var dlAnexos = document.getElementById("dl-anexos");
  var accounts = {}; // codigo -> metadata from /api/cuentas

  function toCents(s) {
    s = String(s || "").replace(/,/g, "").trim();
    if (!s) return 0;
    var n = Number(s);
    return isFinite(n) ? Math.round(n * 100) : NaN;
  }
  function fmt(c) {
    var neg = c < 0;
    c = Math.abs(c);
    var s = (Math.floor(c / 100)).toString().replace(/\B(?=(\d{3})+(?!\d))/g, ",") + "." + String(c % 100).padStart(2, "0");
    return (neg ? "-" : "") + s;
  }

  function totals() {
    var d = 0, h = 0, bad = false;
    body.querySelectorAll("tr").forEach(function (tr) {
      var c = toCents(tr.querySelector("[name=importe]").value);
      if (isNaN(c)) { bad = true; return; }
      if (tr.querySelector("[name=dh]").value === "D") d += c; else h += c;
    });
    document.getElementById("t-debe").textContent = fmt(d);
    document.getElementById("t-haber").textContent = fmt(h);
    var diff = document.getElementById("t-diff");
    if (bad) { diff.textContent = "Hay importes inválidos"; diff.className = "warn"; }
    else if (d !== h) { diff.textContent = "Diferencia " + fmt(d - h); diff.className = "warn"; }
    else { diff.textContent = d ? "Cuadrado" : ""; diff.className = "ok"; }
  }

  var timer;
  function debounce(fn) { clearTimeout(timer); timer = setTimeout(fn, 200); }

  function fill(dl, items, value, label) {
    dl.innerHTML = "";
    items.forEach(function (it) {
      var o = document.createElement("option");
      o.value = it[value];
      o.label = it[label];
      o.textContent = it[label];
      dl.appendChild(o);
    });
  }

  function lookupAccounts(q) {
    return fetch("/api/cuentas?q=" + encodeURIComponent(q)).then(function (r) { return r.json(); }).then(function (list) {
      (list || []).forEach(function (a) { accounts[a.codigo] = a; });
      return list || [];
    });
  }

  function applyAccount(tr) {
    var code = tr.querySelector("[name=cuenta]").value.trim();
    var desc = tr.querySelector(".desc");
    var hidden = tr.querySelector("[name=cuenta_desc]");
    var a = accounts[code];
    var anexo = tr.querySelector("[name=anexo]");
    if (!a) {
      if (code) lookupAccounts(code).then(function () { if (accounts[code]) applyAccount(tr); else { desc.textContent = code ? "cuenta no imputable o inexistente" : ""; desc.className = "desc warn"; } });
      return;
    }
    desc.textContent = a.descripcion + (a.automatica ? " · genera destino" : "");
    desc.className = "desc";
    hidden.value = a.descripcion;
    tr.dataset.tipoAnexo = a.tipo_anexo;
    // readOnly, not disabled: disabled fields are left out of the POST and
    // would shift the per-line arrays the server reads by position.
    anexo.readOnly = !a.tipo_anexo;
    anexo.placeholder = a.tipo_anexo ? "tipo " + a.tipo_anexo : "";
    if (!a.tipo_anexo) anexo.value = "";
    tr.querySelector("[name=cc]").required = a.cc;
    tr.querySelector("[name=num_doc]").required = a.doc;
    tr.querySelector("[name=tipo_doc]").required = a.doc;
    tr.querySelector("[name=fecha_ven]").required = a.venc;
    revisarAnexo(tr);
  }

  // an annex that does not exist yet can be registered without leaving the voucher
  var modal = document.getElementById("anexo-modal");
  var lineaModal = null;

  function revisarAnexo(tr) {
    var input = tr.querySelector("[name=anexo]");
    var tipo = tr.dataset.tipoAnexo;
    var codigo = input.value.trim().toUpperCase();
    function marcar(falta) {
      tr.dataset.anexoFalta = falta ? "1" : "";
      input.classList.toggle("invalid", falta);
      input.title = falta ? "El anexo " + codigo + " no existe" : "";
      return !falta;
    }
    if (!tipo || !codigo) return Promise.resolve(marcar(false));
    return fetch("/api/anexos?tipo=" + encodeURIComponent(tipo) + "&q=" + encodeURIComponent(codigo))
      .then(function (r) { return r.json(); })
      .then(function (l) { return marcar(!(l || []).some(function (a) { return a.codigo === codigo; })); })
      .catch(function () { return marcar(false); });
  }

  function abrirModal(tr) {
    if (!modal) return;
    lineaModal = tr;
    var f = modal.querySelector("form");
    var codigo = tr.querySelector("[name=anexo]").value.trim().toUpperCase();
    var cuenta = tr.querySelector("[name=cuenta]").value.trim();
    f.reset();
    f.querySelector("[name=tipo]").value = tr.dataset.tipoAnexo;
    f.querySelector("[name=codigo]").value = codigo;
    var doc = /^(\d{8}|\d{11})$/.test(codigo);
    if (doc) f.querySelector("[name=ruc]").value = codigo;
    document.getElementById("anexo-modal-motivo").textContent = "La cuenta " + cuenta + " exige anexo tipo " + tr.dataset.tipoAnexo +
      " y el código " + codigo + " no está registrado. Regístrelo para grabar el comprobante.";
    document.getElementById("anexo-modal-error").textContent = "";
    f.querySelectorAll("[data-ubigeo-nombre]").forEach(function (n) { n.textContent = ""; });
    modal.showModal();
    var buscar = f.querySelector("[name=ruc] + button");
    if (doc && buscar) buscar.click(); // fill the name from SUNAT / RENIEC
    f.querySelector(doc ? "[name=descripcion]" : "[name=codigo]").focus();
  }

  if (modal) {
    var mform = modal.querySelector("form");
    mform.addEventListener("submit", function (e) {
      if (!e.submitter || e.submitter.value !== "grabar") return; // Cancelar closes the dialog
      e.preventDefault();
      var err = document.getElementById("anexo-modal-error");
      err.textContent = "";
      e.submitter.disabled = true;
      var boton = e.submitter;
      fetch("/api/anexos", { method: "POST", body: new FormData(mform) })
        .then(function (r) { if (!r.ok) throw new Error(r.status === 403 ? "No tiene permiso para registrar anexos." : "Error " + r.status); return r.json(); })
        .then(function (j) {
          if (j.errores) { err.textContent = j.errores.join("; "); return; }
          modal.close();
          if (!lineaModal) return;
          var input = lineaModal.querySelector("[name=anexo]");
          if (lineaModal.dataset.tipoAnexo === j.tipo) input.value = j.codigo;
          revisarAnexo(lineaModal).then(function () { input.focus(); });
        })
        .catch(function (x) { err.textContent = x.message || "no se pudo registrar el anexo"; })
        .finally(function () { boton.disabled = false; });
    });
  }

  function wire(tr) {
    var cuenta = tr.querySelector("[name=cuenta]");
    cuenta.addEventListener("input", function () {
      var q = cuenta.value.trim();
      if (q.length < 1) return;
      debounce(function () { lookupAccounts(q).then(function (l) { fill(dlCuentas, l, "codigo", "descripcion"); }); });
    });
    cuenta.addEventListener("change", function () { applyAccount(tr); });
    var anexo = tr.querySelector("[name=anexo]");
    anexo.addEventListener("input", function () {
      var tipo = tr.dataset.tipoAnexo;
      if (!tipo) return;
      var q = anexo.value.trim();
      debounce(function () {
        fetch("/api/anexos?tipo=" + encodeURIComponent(tipo) + "&q=" + encodeURIComponent(q))
          .then(function (r) { return r.json(); })
          .then(function (l) { fill(dlAnexos, l || [], "codigo", "descripcion"); });
      });
    });
    anexo.addEventListener("change", function () {
      revisarAnexo(tr).then(function (ok) { if (!ok) abrirModal(tr); });
    });
    tr.querySelector("[name=importe]").addEventListener("input", totals);
    tr.querySelector("[name=dh]").addEventListener("change", totals);
    tr.querySelector("[data-remove]").addEventListener("click", function () {
      if (body.rows.length > 1) { tr.remove(); totals(); }
      else { tr.querySelectorAll("input").forEach(function (i) { i.value = ""; }); totals(); }
    });
    if (cuenta.value) applyAccount(tr);
  }

  Array.prototype.forEach.call(body.rows, wire);

  document.getElementById("add-line").addEventListener("click", function () {
    var last = body.rows[body.rows.length - 1];
    var tr = last.cloneNode(true);
    tr.querySelectorAll("input").forEach(function (i) {
      if (i.name !== "fecha_doc" && i.name !== "glosa_linea") i.value = "";
      i.readOnly = false;
      i.required = false;
    });
    tr.querySelector(".desc").textContent = "";
    // the new line usually balances the previous one
    tr.querySelector("[name=dh]").value = last.querySelector("[name=dh]").value === "D" ? "H" : "D";
    body.appendChild(tr);
    wire(tr);
    tr.querySelector("[name=cuenta]").focus();
  });

  // exchange rate for the voucher date
  var fecha = form.querySelector("[name=fecha]");
  var conv = form.querySelector("[name=conversion]");
  var tc = form.querySelector("[name=tipo_cambio]");
  var info = document.getElementById("tc-info");
  function rate() {
    var manual = conv.value === "especial" || conv.value === "fecha";
    tc.readOnly = !manual;
    if (manual) { info.textContent = "ingrese el tipo de cambio"; info.className = "muted"; return; }
    if (!fecha.value) return;
    fetch("/api/tipo-cambio?fecha=" + fecha.value + "&conv=" + conv.value)
      .then(function (r) { return r.json(); })
      .then(function (j) {
        if (j.error) { tc.value = ""; info.textContent = j.error; info.className = "warn"; return; }
        tc.value = j.tipo_cambio;
        info.textContent = j.fecha ? "del " + j.fecha : "";
        info.className = "muted";
      });
  }
  fecha.addEventListener("change", rate);
  conv.addEventListener("change", rate);
  rate();
  totals();

  // keep the subdiario fixed when editing
  var sub = form.querySelector("[name=subdiario][data-locked]");
  if (sub) {
    var original = sub.value;
    sub.addEventListener("change", function () { sub.value = original; });
  }

  // a missing annex is registered before posting the voucher
  form.addEventListener("submit", function (e) {
    var falta = Array.prototype.find.call(body.rows, function (tr) { return tr.dataset.anexoFalta === "1"; });
    if (falta && modal) {
      e.preventDefault();
      abrirModal(falta);
    }
  });

  // Enter moves to the next field instead of submitting mid-entry
  form.addEventListener("keydown", function (e) {
    if (e.key !== "Enter" || e.target.tagName === "BUTTON" || e.target.tagName === "TEXTAREA") return;
    e.preventDefault();
    var els = Array.prototype.filter.call(form.elements, function (x) { return !x.disabled && x.type !== "hidden" && x.offsetParent; });
    var i = els.indexOf(e.target);
    if (i >= 0 && els[i + 1]) els[i + 1].focus();
  });
})();

// the hotel's public booking page: the rows of the rooms searched follow
// how many rooms are chosen
(function () {
  var sel = document.querySelector("[data-hot-web-habitaciones]");
  if (!sel) return;
  function mostrar() {
    var n = parseInt(sel.value, 10) || 1;
    Array.prototype.forEach.call(document.querySelectorAll("[data-hot-web-fila]"), function (f) {
      f.hidden = parseInt(f.getAttribute("data-hot-web-fila"), 10) > n;
    });
  }
  sel.addEventListener("change", mostrar);
  mostrar();
})();
