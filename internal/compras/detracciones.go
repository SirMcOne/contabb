package compras

// TasasDetraccion are the SPOT rates, in percent, of the goods and services
// of SUNAT table 54 most often bought. They only propose the deposit when
// scheduling a payment, which the user can correct.
var TasasDetraccion = map[string]float64{
	"001": 10,  // azúcar y melaza de caña
	"004": 4,   // recursos hidrobiológicos
	"005": 4,   // maíz amarillo duro
	"008": 4,   // madera
	"009": 10,  // arena y piedra
	"010": 15,  // residuos, subproductos, desechos
	"012": 12,  // intermediación laboral y tercerización
	"014": 4,   // carnes y despojos comestibles
	"017": 4,   // harina, polvo y pellets de pescado
	"019": 10,  // arrendamiento de bienes
	"020": 12,  // mantenimiento y reparación de bienes muebles
	"021": 10,  // movimiento de carga
	"022": 12,  // otros servicios empresariales
	"024": 10,  // comisión mercantil
	"025": 10,  // fabricación de bienes por encargo
	"026": 10,  // servicio de transporte de personas
	"027": 4,   // servicio de transporte de bienes
	"030": 4,   // contratos de construcción
	"031": 10,  // oro gravado con el IGV
	"034": 10,  // minerales metálicos no auríferos
	"035": 1.5, // bienes exonerados del IGV
	"036": 1.5, // oro y demás minerales metálicos exonerados del IGV
	"037": 12,  // demás servicios gravados con el IGV
	"039": 10,  // minerales no metálicos
	"040": 4,   // bien inmueble gravado con el IGV
	"041": 15,  // plomo
}

// MinimoSPOT is the invoice total, in soles, from which the SPOT and the
// IGV withholding apply.
const MinimoSPOT = 70000 // cents: S/ 700.00

// TasaRetencion is the IGV withholding rate, in basis points (3%).
const TasaRetencion = 300
