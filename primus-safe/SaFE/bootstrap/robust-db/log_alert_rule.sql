--
-- PostgreSQL database dump
--

-- Dumped from database version 16.8
-- Dumped by pg_dump version 16.8




--
-- Name: log_alert_rule; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.log_alert_rule (
    id bigint NOT NULL,
    name character varying(256) NOT NULL,
    severity character varying(32) DEFAULT 'warning'::character varying NOT NULL,
    pattern text NOT NULL,
    pattern_type character varying(32) DEFAULT 'contains'::character varying NOT NULL,
    target_field character varying(64) DEFAULT 'message'::character varying NOT NULL,
    threshold_count integer DEFAULT 1 NOT NULL,
    window_seconds integer DEFAULT 300 NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    cluster_name character varying(128),
    namespace_filter character varying(256),
    created_at timestamp with time zone DEFAULT now(),
    updated_at timestamp with time zone DEFAULT now()
);


--
-- Name: log_alert_rule_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.log_alert_rule_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: log_alert_rule_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.log_alert_rule_id_seq OWNED BY public.log_alert_rule.id;


--
-- Name: log_alert_rule id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.log_alert_rule ALTER COLUMN id SET DEFAULT nextval('public.log_alert_rule_id_seq'::regclass);


--
-- Name: log_alert_rule log_alert_rule_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.log_alert_rule
    ADD CONSTRAINT log_alert_rule_pkey PRIMARY KEY (id);


--
-- Name: idx_log_alert_rule_enabled; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_log_alert_rule_enabled ON public.log_alert_rule USING btree (enabled, cluster_name);


--
-- PostgreSQL database dump complete
--

