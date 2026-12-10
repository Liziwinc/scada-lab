// Эмулятор ПЛК реактора (Modbus TCP).
//
// IR0 - температура x10, IR1 - мощность нагревателя (факт)
// HR0 - задание мощности, %, HR1 - амплитуда шума x10
// C0 - охладитель, C1 - имитация утечки газа, DI0 - датчик газа
//
// dT/dt = A*P - B*(T - T_amb) - C*cooler*(T - T_cool)

#include <modbus/modbus.h>

#include <sys/select.h>
#include <sys/socket.h>
#include <unistd.h>

#include <algorithm>
#include <atomic>
#include <cerrno>
#include <chrono>
#include <cmath>
#include <csignal>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <mutex>
#include <random>
#include <string>
#include <thread>

namespace {

constexpr int IR_TEMPERATURE = 0;
constexpr int IR_HEATER_ACTUAL = 1;
constexpr int HR_HEATER_SETPOINT = 0;
constexpr int HR_NOISE = 1;
constexpr int COIL_COOLER = 0;
constexpr int COIL_GAS_LEAK = 1;
constexpr int DI_GAS = 0;

constexpr double T_AMB = 20.0;
constexpr double T_COOL = 10.0;
constexpr double A = 0.02;   // °C/с на 1 %
constexpr double B = 0.008;
constexpr double C = 0.03;
constexpr double DT = 0.1;   // шаг, с

std::atomic<bool> g_running{true};

void on_signal(int) { g_running = false; }

struct Config {
    int port = 5020;
    double speed = 1.0;
    int heater_default = 50;
};

int env_int(const char* name, int def) {
    const char* v = std::getenv(name);
    return v ? std::atoi(v) : def;
}

double env_double(const char* name, double def) {
    const char* v = std::getenv(name);
    return v ? std::atof(v) : def;
}

Config parse_config(int argc, char** argv) {
    Config cfg;
    cfg.port = env_int("PLC_PORT", cfg.port);
    cfg.speed = env_double("PLC_SPEED", cfg.speed);
    cfg.heater_default = env_int("PLC_HEATER", cfg.heater_default);
    for (int i = 1; i < argc; ++i) {
        std::string a = argv[i];
        auto next = [&]() -> const char* {
            if (i + 1 >= argc) {
                std::fprintf(stderr, "Нет значения для %s\n", a.c_str());
                std::exit(2);
            }
            return argv[++i];
        };
        if (a == "--port") cfg.port = std::atoi(next());
        else if (a == "--speed") cfg.speed = std::atof(next());
        else if (a == "--heater") cfg.heater_default = std::atoi(next());
        else {
            std::fprintf(stderr,
                         "Использование: %s [--port 5020] [--speed 1.0] [--heater 50]\n",
                         argv[0]);
            std::exit(a == "--help" || a == "-h" ? 0 : 2);
        }
    }
    return cfg;
}

// create_mapping создаёт карту регистров и задаёт начальные значения.
modbus_mapping_t* create_mapping(const Config& cfg) {
    modbus_mapping_t* map = modbus_mapping_new(2, 1, 2, 2);
    if (map == nullptr) {
        return nullptr;
    }
    map->tab_registers[HR_HEATER_SETPOINT] =
        static_cast<uint16_t>(cfg.heater_default);
    map->tab_input_registers[IR_TEMPERATURE] =
        static_cast<uint16_t>(static_cast<int16_t>(std::lround(T_AMB * 10)));
    return map;
}

// simulate пересчитывает модель реактора в отдельном потоке.
void simulate(modbus_mapping_t* map, std::mutex& mtx, const Config& cfg) {
    double t = T_AMB;
    std::mt19937 rng(std::random_device{}());
    std::uniform_real_distribution<double> noise(-1.0, 1.0);

    for (int i = 1; g_running; ++i) {
        int heater = 0;
        double noise_amp = 0.0;
        int cooler = 0;
        int gas = 0;
        {
            std::lock_guard<std::mutex> lock(mtx);
            heater = std::clamp<int>(map->tab_registers[HR_HEATER_SETPOINT], 0, 100);
            noise_amp = map->tab_registers[HR_NOISE] / 10.0;
            cooler = map->tab_bits[COIL_COOLER] ? 1 : 0;
            gas = map->tab_bits[COIL_GAS_LEAK] ? 1 : 0;
        }

        const double h = DT * cfg.speed;
        t += h * (A * heater - B * (t - T_AMB) - C * cooler * (t - T_COOL));

        const double measured = t + noise_amp * noise(rng);

        {
            std::lock_guard<std::mutex> lock(mtx);
            map->tab_input_registers[IR_TEMPERATURE] =
                static_cast<uint16_t>(static_cast<int16_t>(std::lround(measured * 10)));
            map->tab_input_registers[IR_HEATER_ACTUAL] =
                static_cast<uint16_t>(heater);
            map->tab_input_bits[DI_GAS] = static_cast<uint8_t>(gas);
        }

        if (i % 10 == 0) {
            std::printf("T=%5.1f °C heater=%3d %% cooler=%s gas=%d\n",
                        measured, heater, cooler ? "ON" : "OFF", gas);
            std::fflush(stdout);
        }

        std::this_thread::sleep_for(std::chrono::duration<double>(DT));
    }
}

// serve обслуживает клиентов Modbus TCP через select().
void serve(modbus_t* ctx, int server, modbus_mapping_t* map, std::mutex& mtx) {
    fd_set clients;
    FD_ZERO(&clients);
    FD_SET(server, &clients);
    int maxfd = server;
    uint8_t req[MODBUS_TCP_MAX_ADU_LENGTH];

    while (g_running) {
        fd_set ready = clients;
        timeval tv{0, 200000};
        int n = select(maxfd + 1, &ready, nullptr, nullptr, &tv);
        if (n < 0) {
            if (errno == EINTR) {
                continue;
            }
            std::perror("select");
            break;
        }
        if (n == 0) {
            continue;
        }
        for (int fd = 0; fd <= maxfd; ++fd) {
            if (!FD_ISSET(fd, &ready)) {
                continue;
            }
            if (fd == server) {
                int client = accept(server, nullptr, nullptr);
                if (client < 0) {
                    std::perror("accept");
                    continue;
                }
                FD_SET(client, &clients);
                if (client > maxfd) {
                    maxfd = client;
                }
                std::printf("Клиент подключён (fd=%d)\n", client);
                std::fflush(stdout);
                continue;
            }
            modbus_set_socket(ctx, fd);
            int len = modbus_receive(ctx, req);
            if (len > 0) {
                std::lock_guard<std::mutex> lock(mtx);
                modbus_reply(ctx, req, len, map);
            } else if (len < 0) {
                close(fd);
                FD_CLR(fd, &clients);
                while (maxfd > server && !FD_ISSET(maxfd, &clients)) {
                    --maxfd;
                }
                std::printf("Клиент отключён (fd=%d)\n", fd);
                std::fflush(stdout);
            }
        }
    }

    for (int fd = 0; fd <= maxfd; ++fd) {
        if (fd != server && FD_ISSET(fd, &clients)) {
            close(fd);
        }
    }
}

}  // namespace

// main запускает сервер, поток модели и корректно останавливает их.
int main(int argc, char** argv) {
    Config cfg = parse_config(argc, argv);

    std::signal(SIGINT, on_signal);
    std::signal(SIGTERM, on_signal);
    std::signal(SIGPIPE, SIG_IGN);

    modbus_mapping_t* map = create_mapping(cfg);
    if (map == nullptr) {
        std::fprintf(stderr, "ошибка карты регистров: %s\n", modbus_strerror(errno));
        return 1;
    }

    modbus_t* ctx = modbus_new_tcp(nullptr, cfg.port);
    if (ctx == nullptr) {
        std::fprintf(stderr, "ошибка контекста: %s\n", modbus_strerror(errno));
        modbus_mapping_free(map);
        return 1;
    }

    int server = modbus_tcp_listen(ctx, 16);
    if (server < 0) {
        std::fprintf(stderr, "ошибка прослушивания: %s\n", modbus_strerror(errno));
        modbus_free(ctx);
        modbus_mapping_free(map);
        return 1;
    }

    std::printf("PLC emulator: Modbus TCP на порту %d, ускорение x%.1f\n",
                cfg.port, cfg.speed);
    std::fflush(stdout);

    std::mutex mtx;
    std::thread sim(simulate, map, std::ref(mtx), std::cref(cfg));

    serve(ctx, server, map, mtx);

    std::printf("Остановка...\n");
    std::fflush(stdout);

    sim.join();
    close(server);
    modbus_free(ctx);
    modbus_mapping_free(map);
    return 0;
}
