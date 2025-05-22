package main

/*import (
	"fmt"

	"github.com/spf13/viper"
)

type Config struct {
	QuantumTicks           int    `mapstructure:"quantum_ticks"`
	GradoMultiprogramacion int    `mapstructure:"grado_de_multiprogramacion"`
	Algoritmo              string `mapstructure:"algoritmo"`
}

func CargarConfig() Config {
	viper.SetConfigName("cpu")   // sin extensión
	viper.SetConfigType("yaml")  // tipo de archivo
	viper.AddConfigPath("./cpu") // carpeta donde está el YAML

	if err := viper.ReadInConfig(); err != nil {
		panic(fmt.Errorf("Error leyendo config: %w", err))
	}

	var cfg Config
	if err := viper.Unmarshal(&cfg); err != nil {
		panic(fmt.Errorf("Error mapeando config: %w", err))
	}

	fmt.Println("⚙️ Config cargada: ", cfg)
	return cfg
}*/
