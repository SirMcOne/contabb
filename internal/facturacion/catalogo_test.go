package facturacion

import (
	"strings"
	"testing"

	"contabb/internal/localization/pe/cpe"
)

func TestCatalogo(t *testing.T) {
	s, _, ctx, emp := setup(t)
	if err := s.GuardarCategoria(ctx, emp, Categoria{Codigo: "mer", Descripcion: "MERCADERÍAS", CuentaVentas: "NOEXISTE"}); err == nil {
		t.Fatal("category with a missing account accepted")
	}
	if err := s.GuardarCategoria(ctx, emp, Categoria{Codigo: "mer", Descripcion: "MERCADERÍAS", Activo: true}); err != nil {
		t.Fatal(err)
	}
	// a service is never stocked, and goods only once inventories are on
	if err := s.GuardarProducto(ctx, emp, Producto{Codigo: "ASES", Descripcion: "ASESORÍA", Tipo: "S", Inventariable: true}); err == nil {
		t.Fatal("stocked service accepted")
	}
	caja := Producto{Codigo: "caja", Descripcion: "CAJA DE CARTÓN", Tipo: "B", Categoria: "MER", ValorUnitario: "5", ValorCompra: "3.20",
		Inventariable: true, Activo: true}
	if err := s.GuardarProducto(ctx, emp, caja); err == nil || !strings.Contains(err.Error(), "active primero los inventarios") {
		t.Fatalf("stocked item without inventories: %v", err)
	}
	caja.Inventariable = false
	if err := s.GuardarProducto(ctx, emp, caja); err != nil {
		t.Fatal(err)
	}
	p, err := s.Producto(ctx, emp, "CAJA")
	if err != nil || p.Tipo != "B" || p.Categoria != "MER" || p.ValorCompra != "3.2" || p.Unidad != "NIU" {
		t.Fatalf("item: %v %+v", err, p)
	}
	if err := s.EliminarCategoria(ctx, emp, "MER"); err == nil {
		t.Fatal("category in use deleted")
	}
	s.pool.Exec(ctx, `INSERT INTO compras_config (empresa_id, inventario) VALUES ($1, true)`, emp)
	caja.Inventariable = true
	if err := s.GuardarProducto(ctx, emp, caja); err != nil {
		t.Fatal(err)
	}

	// importing: every row is checked before saving
	filas := [][]string{
		{"Código", "Descripción", "Tipo", "Unidad", "Precio venta", "Valor compra", "Categoría", "Inventariable"},
		{"SERV1", "MANTENIMIENTO", "S", "ZZ", "1.200,50", "", "", "N"},
		{"CAJA", "CAJA DE CARTÓN GRANDE", "B", "NIU", "6", "3,5", "MER", "S"},
		{"SERV2", "INSTALACIÓN", "S", "", "100", "", "NOEXISTE", "S"},
	}
	n, malas, err := s.ImportarProductos(ctx, emp, filas)
	if err != nil || n != 0 || len(malas) != 1 || malas[0].Fila != 4 || len(malas[0].Errores) != 2 {
		t.Fatalf("import with errors: %v %d %+v", err, n, malas)
	}
	filas[3][6], filas[3][7] = "", "N"
	if n, malas, err = s.ImportarProductos(ctx, emp, filas); err != nil || n != 3 || len(malas) != 0 {
		t.Fatalf("import: %v %d %+v", err, n, malas)
	}
	if p, _ = s.Producto(ctx, emp, "SERV1"); p.ValorUnitario != "1200.5" || p.Tipo != "S" {
		t.Fatalf("imported service: %+v", p)
	}
	if p, _ = s.Producto(ctx, emp, "SERV2"); p.Unidad != "ZZ" {
		t.Fatalf("a service defaults to ZZ: %+v", p)
	}
	if p, _ = s.Producto(ctx, emp, "CAJA"); p.Descripcion != "CAJA DE CARTÓN GRANDE" || p.ValorCompra != "3.5" {
		t.Fatalf("updated item: %+v", p)
	}
	// the point-of-sale columns: a barcode imported, then kept by a file without the column
	barras := [][]string{{"codigo", "descripcion", "codigo_barras"}, {"CAJA", "CAJA DE CARTÓN GRANDE", "7750000000017"},
		{"SERV1", "MANTENIMIENTO", "7750000000017"}}
	if _, malas, err := s.ImportarProductos(ctx, emp, barras); err != nil || len(malas) != 1 {
		t.Fatalf("a barcode twice in the file: %v %+v", err, malas)
	}
	barras[2][2] = ""
	if n, malas, err := s.ImportarProductos(ctx, emp, barras); err != nil || n != 2 || len(malas) != 0 {
		t.Fatalf("barcodes: %v %d %+v", err, n, malas)
	}
	if _, _, err := s.ImportarProductos(ctx, emp, filas); err != nil {
		t.Fatal(err)
	}
	if p, _ = s.Producto(ctx, emp, "CAJA"); p.CodigoBarras != "7750000000017" {
		t.Fatalf("the barcode was lost by an import without the column: %+v", p)
	}

	// a price list replaces the catalogue's value
	if err := s.GuardarListaPrecios(ctx, emp, ListaPrecios{Codigo: "may", Descripcion: "MAYORISTAS", Activo: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarPrecios(ctx, emp, "MAY", map[string]string{"CAJA": "4.80", "SERV1": ""}); err != nil {
		t.Fatal(err)
	}
	vender, err := s.ProductosParaVender(ctx, emp, "", "MAY")
	if err != nil {
		t.Fatal(err)
	}
	valores := map[string]string{}
	for _, p := range vender {
		valores[p.Codigo] = p.ValorUnitario
	}
	if valores["CAJA"] != "4.8" || valores["SERV1"] != "1200.5" {
		t.Fatalf("list prices: %v", valores)
	}
	precios, _ := s.PreciosDeLista(ctx, emp, "MAY")
	if len(precios) != 3 {
		t.Fatalf("prices of the list: %+v", precios)
	}

	// the lines of a sales order follow its items
	id, err := s.GuardarOrden(ctx, emp, 0, 0, cpe.Comprobante{FechaEmision: "2026-11-04", ClienteTipoDoc: "6", ClienteDoc: "20101710913",
		ClienteNombre: "CLIENTE", Items: []cpe.Item{{Producto: "CAJA", Unidad: "NIU", Descripcion: "CAJA", Cantidad: "10", ValorUnitario: "4.80", TipoIGV: 1},
			{Producto: "SERV1", Unidad: "ZZ", Descripcion: "MANTENIMIENTO", Cantidad: "1", ValorUnitario: "100", TipoIGV: 1}}}, "MAY")
	if err != nil {
		t.Fatal(err)
	}
	var lineas int
	var total string
	s.pool.QueryRow(ctx, `SELECT count(*), sum(total)::text FROM ordenes_venta_lineas WHERE orden_id=$1`, id).Scan(&lineas, &total)
	if o, _ := s.Orden(ctx, emp, id); lineas != 2 || total != "174.64" || o.Lista != "MAY" {
		t.Fatalf("order lines: %d %s %+v", lineas, total, o)
	}
}
