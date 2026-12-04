// Command contabb is the accounting server plus its maintenance commands.
//
//	contabb migrar                   aplica el esquema de base de datos
//	contabb licencia -codigo L -nombre "..." [-subdominio S -plan enterprise]   crea o modifica una licencia
//	contabb usuario -licencia L -alias X [-admin]   crea o resetea un usuario (pide la clave por stdin)
//	contabb plataforma -correo C [-nombre N]   crea o resetea un usuario de la consola (pide la clave por stdin)
//	contabb empresa -licencia L -codigo 0001 -nombre "..." [-ruc R]   crea una empresa con tablas y plan básicos
//	contabb servir                   inicia el servidor web
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/config"
	"contabb/internal/contab"
	"contabb/internal/correo"
	"contabb/internal/cumplimiento"
	"contabb/internal/db"
	"contabb/internal/decolecta"
	"contabb/internal/ia"
	_ "contabb/internal/localization/pe" // registers Peru
	"contabb/internal/password"
	"contabb/internal/planilla"
	"contabb/internal/plataforma"
	"contabb/internal/secreto"
	"contabb/internal/web"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) < 2 {
		usage()
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		log.Fatal("migración: ", err)
	}

	if err := db.GrantApp(ctx, pool); err != nil {
		log.Fatal("permisos: ", err)
	}

	switch os.Args[1] {
	case "migrar":
		fmt.Println("Esquema al día.")
	case "licencia":
		fs := flag.NewFlagSet("licencia", flag.ExitOnError)
		codigo := fs.String("codigo", "", "código de la licencia: hasta 8 letras minúsculas o números")
		nombre := fs.String("nombre", "", "nombre del cliente")
		sub := fs.String("subdominio", "", "subdominio propio (plan enterprise), hasta 8 caracteres")
		plan := fs.String("plan", "mype", "mype o enterprise")
		fs.Parse(os.Args[2:])
		var subdominio *string
		if *sub != "" {
			subdominio = sub
		}
		if _, err := pool.Exec(ctx, `INSERT INTO licencias (codigo, nombre, subdominio, plan) VALUES (lower($1), upper($2), lower($3), $4)
			ON CONFLICT (codigo) DO UPDATE SET nombre = EXCLUDED.nombre, subdominio = EXCLUDED.subdominio, plan = EXCLUDED.plan`,
			*codigo, *nombre, subdominio, *plan); err != nil {
			log.Fatal(err)
		}
		fmt.Println("Licencia guardada. Cree su administrador con: contabb usuario -licencia", strings.ToLower(*codigo), "-alias ADMIN -admin")
	case "usuario":
		fs := flag.NewFlagSet("usuario", flag.ExitOnError)
		lic := fs.String("licencia", "", "código de la licencia")
		alias := fs.String("alias", "", "alias de acceso")
		nombre := fs.String("nombre", "", "nombre completo")
		admin := fs.Bool("admin", false, "administrador de la licencia")
		fs.Parse(os.Args[2:])
		ctx := conLicencia(ctx, pool, *lic)
		if *alias == "" {
			log.Fatal("falta -alias")
		}
		fmt.Fprint(os.Stderr, "Clave: ")
		pw, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		pw = strings.TrimRight(pw, "\r\n")
		if len(pw) < 8 {
			log.Fatal("la clave debe tener al menos 8 caracteres")
		}
		hash, err := password.Hash(pw)
		if err != nil {
			log.Fatal(err)
		}
		if *nombre == "" {
			*nombre = *alias
		}
		if _, err := pool.Exec(ctx, `INSERT INTO usuarios (alias, nombre, password_hash, es_admin) VALUES (upper($1), $2, $3, $4)
			ON CONFLICT (licencia_id, alias) DO UPDATE SET password_hash = EXCLUDED.password_hash, es_admin = EXCLUDED.es_admin, activo = true`,
			*alias, *nombre, hash, *admin); err != nil {
			log.Fatal(err)
		}
		fmt.Println("Usuario guardado.")
	case "plataforma":
		fs := flag.NewFlagSet("plataforma", flag.ExitOnError)
		correo := fs.String("correo", "", "correo con el que ingresa a la consola")
		nombre := fs.String("nombre", "", "nombre")
		fs.Parse(os.Args[2:])
		fmt.Fprint(os.Stderr, "Clave (mínimo 12 caracteres): ")
		pw, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if err := plataforma.New(pool, nil).GuardarUsuario(ctx, *correo, *nombre, strings.TrimRight(pw, "\r\n")); err != nil {
			log.Fatal(err)
		}
		fmt.Println("Usuario de la consola guardado. Ingrese en /plataforma.")
	case "empresa":
		fs := flag.NewFlagSet("empresa", flag.ExitOnError)
		lic := fs.String("licencia", "", "código de la licencia")
		codigo := fs.String("codigo", "", "código de la empresa (ej. 0001)")
		nombre := fs.String("nombre", "", "razón social")
		ruc := fs.String("ruc", "", "número de identificación fiscal (RUC en Perú)")
		pais := fs.String("pais", "PE", "país de la empresa (código ISO de dos letras)")
		plan := fs.String("plan", "basico", "plan de cuentas: basico, intermedio o completo")
		fs.Parse(os.Args[2:])
		if _, err := contab.New(pool).CrearEmpresaConPlan(conLicencia(ctx, pool, *lic), *codigo, *nombre, *ruc, strings.ToUpper(*pais), *plan); err != nil {
			log.Fatal(err)
		}
		fmt.Println("Empresa creada.")
	case "servir":
		app := pool
		switch {
		case cfg.AppDatabaseURL != "":
			if app, err = db.Open(ctx, cfg.AppDatabaseURL); err != nil {
				log.Fatal(err)
			}
			defer app.Close()
		case cfg.SinRLS:
			log.Print("ATENCIÓN: CONTABB_SIN_RLS=1, la web usa el rol dueño y la base no separa las licencias")
		default:
			log.Fatal("falta CONTABB_APP_DATABASE_URL (conexión con el rol " + db.AppRole + ")")
		}
		web.SecureCookies = cfg.HTTPS
		srv, err := web.New(app)
		if err != nil {
			log.Fatal(err)
		}
		srv.Dominio = cfg.Dominio
		if cfg.Decolecta != "" {
			srv.UsarDecolecta(decolecta.New(cfg.Decolecta))
		}
		caja, err := secreto.New(cfg.ClaveMaestra)
		if err != nil {
			log.Fatal(err)
		}
		if caja == nil {
			log.Print("sin CONTABB_CLAVE_MAESTRA: no se podrán guardar credenciales de facturación")
		}
		srv.UsarClaveMaestra(caja)
		// the platform console writes licences: it needs the owner's role
		pla := plataforma.New(pool, caja)
		pla.Respaldar = plataforma.PgDump(cfg.DatabaseURL)
		srv.UsarPlataforma(pla)
		srv.UsarLegislacion(planilla.New(pool, nil, nil))
		srv.UsarCronograma(cumplimiento.NuevoCronograma(pool))
		if cfg.SMTPServidor != "" {
			puerto, _ := strconv.Atoi(cfg.SMTPPuerto)
			srv.UsarCorreo(correo.Config{Servidor: cfg.SMTPServidor, Puerto: puerto, Usuario: cfg.SMTPUsuario,
				Clave: cfg.SMTPClave, Remitente: cfg.SMTPRemitente})
		}
		if iaCfg := (ia.Config{Proyecto: cfg.IAProyecto, Region: cfg.IARegion, Modelo: cfg.IAModelo,
			Credenciales: cfg.IACredenciales, ClaveAPI: cfg.IAClave}); iaCfg.Activa() {
			modelo, err := ia.NuevoGemini(iaCfg)
			if err != nil {
				log.Fatal(err)
			}
			srv.UsarIA(modelo)
		}
		log.Printf("contabb escuchando en http://%s", cfg.Addr)
		if err := srv.ListenAndServe(ctx, cfg.Addr); err != nil {
			log.Fatal(err)
		}
	default:
		usage()
	}
}

// conLicencia limits ctx to the licence with the given code.
func conLicencia(ctx context.Context, pool *pgxpool.Pool, codigo string) context.Context {
	var id int
	if err := pool.QueryRow(ctx, `SELECT id FROM licencias WHERE codigo = lower($1)`, codigo).Scan(&id); err != nil {
		log.Fatalf("licencia %q no encontrada (use -licencia)", codigo)
	}
	return db.ConLicencia(ctx, id)
}

func usage() {
	fmt.Fprintln(os.Stderr, "uso: contabb migrar | licencia -codigo L -nombre N | usuario -licencia L -alias X [-admin] | empresa -licencia L -codigo C -nombre N | plataforma -correo C | servir")
	os.Exit(2)
}
