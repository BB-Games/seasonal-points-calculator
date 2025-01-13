# Surf Seasonal Calculator
This repository contains a Go application that calculates points in a Eurovision style (12-1) for the best surfers in a given season. This functionality has been moved out of the game mode to separate concerns and allow running multiple servers with the same maps if needed.

## Usage

Run the application with the desired location:
```sh
./surf-seasonal-calculator
```

If we don't want the application to run on cron, we can run the application with `--runnow` for it to run calculations immediately. 

## Environment Variables

The following Docker secrets / environment variables are available.

### Docker Secrets
- `SEASONAL_CALC_MYSQL_HOST`: The hostname for the MySQL database.
- `SEASONAL_CALC_MYSQL_USER`: The username for the MySQL database.
- `SEASONAL_CALC_MYSQL_PASS`: The password for the MySQL database.
- `SEASONAL_CALC_MYSQL_SCHEMA`: The schema name for the MySQL database.
- `SEASONAL_CALC_API_KEY`: The API key for accessing the seasonal calculation service.

### Environment Variables (used if Docker secrets are not available):
- `SEACALC_DB_HOST`: The hostname for the MySQL database (default: `localhost`).
- `SEACALC_DB_USER`: The username for the MySQL database (default: `""`).
- `SEACALC_DB_PASS`: The password for the MySQL database (default: `""`).
- `SEACALC_DB_SCHEMA`: The schema name for the MySQL database (default: `""`).
- `SEACALC_API_KEY`: The API key for accessing the seasonal calculation service (default: `""`).

Furthermore, for cron purposes the `TZ` environment variable can be set to the desired timezone (default: "UTC").