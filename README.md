# Project Management Tool

A backend-driven project management application built with **Go and PostgreSQL**. The goal is to provide a structured platform for managing projects, organizing tasks, assigning responsibilities, and tracking progress.

## Project Status

**Current milestone:** User Registration

Implemented:
- Go project structure and Gin HTTP server
- PostgreSQL database connection using pgx
- Database migrations using Goose
- User registration endpoint
- Input validation and email normalization
- Password hashing using bcrypt
- Duplicate email protection
- Automated unit tests for user registration and HTTP handlers
- Health and readiness endpoints

Planned:
- User login and authentication
- Project creation and management
- Task creation and assignment
- Task status management
- Task comments
- Authorization and access control
- Web-based user interface

## Technology Stack

| Technology | Purpose |
|---|---|
| Go | Backend programming language |
| Gin | HTTP framework |
| PostgreSQL | Relational database |
| pgx | PostgreSQL driver and connection pool |
| Goose | Database migrations |
| bcrypt | Password hashing |
| Go testing | Automated tests |

## Project Structure

```text
CodeAlpha_ProjectManagementTool/
│
├── cmd/
│   └── api/
│       └── main.go
│
├── internal/
│   ├── auth/
│   │   ├── handler.go
│   │   └── handler_test.go
│   │
│   ├── database/
│   │   └── postgres.go
│   │
│   ├── users/
│   │   ├── model.go
│   │   ├── repository.go
│   │   ├── service.go
│   │   └── service_test.go
│   │
│   ├── projects/
│   ├── tasks/
│   ├── comments/
│   └── middleware/
│
├── migrations/
│   └── 20261208144524_create_users_table.sql
│
├── web/
│   ├── templates/
│   └── static/
│       ├── css/
│       ├── js/
│       └── images/
│
├── .env.example
├── .gitignore
├── go.mod
├── go.sum
└── README.md
```

## Prerequisites

Install the following before running the application:

- Go 1.27 or compatible version
- PostgreSQL 15 or compatible version
- Git
- Goose CLI

## Installation and Setup

### 1. Clone the repository

```bash
git clone https://github.com/Hailion/CodeAlpha_ProjectManagementTool.git
cd CodeAlpha_ProjectManagementTool
```

### 2. Install dependencies

```bash
go mod download
```

### 3. Configure environment variables

Create a `.env` file using the example:

**PowerShell:**

```powershell
Copy-Item .env.example .env
```

Update `.env` with your local PostgreSQL credentials:

```env
DB_HOST=localhost
DB_PORT=5432
DB_USER=project_manager_user
DB_PASSWORD=your_database_password
DB_NAME=project_management_tool
DB_SSLMODE=disable

PORT=8080
```

Never commit your actual `.env` file or database credentials.

### 4. Create the PostgreSQL database

Create a database and a dedicated database user in PostgreSQL.

For example:

```sql
CREATE USER project_manager_user WITH PASSWORD 'your_database_password';

CREATE DATABASE project_management_tool
OWNER project_manager_user;
```

Use the same credentials in your `.env` file.

### 5. Run database migrations

Install Goose if it is not already installed:

```bash
go install github.com/pressly/goose/v3/cmd/goose@latest
```

Configure Goose using your environment variables, then run:

```bash
goose -dir ./migrations postgres "$GOOSE_DBSTRING" up
```

To check migration status:

```bash
goose -dir ./migrations postgres "$GOOSE_DBSTRING" status
```

### 6. Start the API server

```bash
go run ./cmd/api
```

The API will be available at:

```text
http://localhost:8080
```

## API Endpoints

### Health Check

`GET /health`

Checks whether the API server is running.

Example response:

```json
{
  "status": "healthy",
  "service": "project-management-api"
}
```

### Readiness Check

`GET /ready`

Checks whether the API can communicate with PostgreSQL.

### User Registration

`POST /api/v1/auth/register`

Registers a new user.

Request body:

```json
{
  "first_name": "Test",
  "last_name": "User",
  "email": "testuser@example.com",
  "password": "SecurePass123"
}
```

Successful response: `201 Created`

```json
{
  "message": "user registered successfully",
  "user": {
    "id": 1,
    "first_name": "Test",
    "last_name": "User",
    "email": "testuser@example.com"
  }
}
```

Possible error responses:

| Status | Description |
|---|---|
| 400 | Invalid request or input |
| 409 | Email address already registered |
| 500 | Internal server error |

Passwords are hashed using bcrypt before storage. Password hashes are excluded from API responses.

## Architecture

The backend follows a layered architecture:

```text
Client
  |
  v
HTTP Handler
  |
  v
Service Layer
  |
  v
Repository Layer
  |
  v
PostgreSQL
```

**HTTP Handler:** Receives requests, validates request structure, and returns HTTP responses.

**Service Layer:** Handles business rules, validation, and password hashing.

**Repository Layer:** Handles database queries and persistence.

**Database:** Stores application data in PostgreSQL.

This separation makes the application easier to maintain, test, and extend.

## Testing

Run all automated tests:

```bash
go test ./...
```

Run tests with detailed output:

```bash
go test -v ./...
```

Run static analysis:

```bash
go vet ./...
```

## Security Considerations

- Passwords are hashed using bcrypt.
- Password hashes are never returned in registration responses.
- Email addresses are normalized to lowercase.
- PostgreSQL enforces unique email addresses.
- Database credentials are stored in environment variables.
- Request validation is performed in the service layer.

## Development Roadmap

- [x] Initialize Go project and database foundation
- [x] Create users database migration
- [x] Implement user registration
- [x] Implement password hashing
- [x] Add registration unit tests
- [x] Add registration HTTP handler tests
- [ ] Add login and authentication
- [ ] Implement project management
- [ ] Implement task management and assignment
- [ ] Implement task status tracking
- [ ] Implement comments
- [ ] Add authorization and access control
- [ ] Build the web interface
- [ ] Add integration tests and deployment configuration

## Author

**Haileamlak Gashaw**

GitHub: [@Hailion](https://github.com/Hailion)

---

Developed as part of the CodeAlpha internship project.
